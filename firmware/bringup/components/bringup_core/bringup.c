#include "bringup.h"

#include <stdarg.h>
#include <stdio.h>
#include <string.h>

#define PROMPT_TIMEOUT_MS 300000u // motor is off at these prompts
#define GATE_DISCHARGE_MS 5       // about 10x R2 * Cgate (100k * 4.4 nF)
#define PWM_TOLERANCE_PCT 5
#define MIN_LOAD_MA 10

typedef struct {
    const bu_config_t *cfg;
    const bu_hal_t *hal;
    bu_result_t *res;
    bool pwm_pin_ok;
} run_t;

static void say(run_t *r, const char *fmt, ...) __attribute__((format(printf, 2, 3)));
static bu_status_t result(bu_result_t *o, bu_status_t st, const char *code, const char *fmt, ...)
    __attribute__((format(printf, 4, 5)));

static void say(run_t *r, const char *fmt, ...)
{
    char line[240];
    va_list ap;
    va_start(ap, fmt);
    vsnprintf(line, sizeof line, fmt, ap);
    va_end(ap);
    r->hal->print(r->hal->ctx, line);
}

static bu_status_t result(bu_result_t *o, bu_status_t st, const char *code, const char *fmt, ...)
{
    va_list ap;
    o->status = st;
    o->code = code;
    va_start(ap, fmt);
    vsnprintf(o->detail, sizeof o->detail, fmt, ap);
    va_end(ap);
    return st;
}

bool bu_parse_uint(const char *s, int max, int *out)
{
    long v = 0;
    if (!*s)
        return false;
    for (; *s; s++) {
        if (*s < '0' || *s > '9')
            return false;
        v = v * 10 + (*s - '0');
        if (v > max)
            return false;
    }
    *out = (int)v;
    return true;
}

const char *bu_pin_issue(const bu_config_t *cfg, int g, bool motor_output)
{
    if (g < 0 || g > 39 || g == 20 || g == 24 || (g >= 28 && g <= 31))
        return "no_such_gpio";
    if (g >= 34)
        return "input_only";
    if (g >= 6 && g <= 11)
        return "flash_pin";
    if (g == cfg->pin_console_tx || g == cfg->pin_console_rx)
        return "console_pin";
    // The ROM or the boot straps toggle these before the firmware has control.
    if (motor_output && (g == 0 || g == 2 || g == 5 || g == 12 || g == 14 || g == 15))
        return "boot_glitch_pin";
    return NULL;
}

static bool ask_yes(run_t *r, const char *question)
{
    char buf[16];
    say(r, "%s [yes/no]: ", question);
    int n = r->hal->read_line(r->hal->ctx, buf, sizeof buf, PROMPT_TIMEOUT_MS);
    return n >= 0 && strcmp(buf, "yes") == 0;
}

static void motor_off(run_t *r)
{
    if (r->pwm_pin_ok)
        r->hal->gate_drive(r->hal->ctx, false);
}

static bu_status_t step_boot(run_t *r, bu_result_t *o)
{
    switch (r->hal->reset_reason(r->hal->ctx)) {
    case BU_RESET_BROWNOUT:
        return result(o, BU_FAIL, "brownout", "last reset was a brownout: check 5 V under load");
    case BU_RESET_WATCHDOG:
        return result(o, BU_FAIL, "watchdog", "last reset was a watchdog; power-cycle before retrying");
    case BU_RESET_PANIC:
        return result(o, BU_FAIL, "panic", "last reset was a firmware crash; power-cycle before retrying");
    default:
        return result(o, BU_PASS, "ok", "clean reset");
    }
}

static bu_status_t step_pins(run_t *r, bu_result_t *o)
{
    const bu_config_t *c = r->cfg;
    const char *why = bu_pin_issue(c, c->pin_pwm, true);
    if (why)
        return result(o, BU_FAIL, why, "PWM on GPIO%d cannot drive the motor gate", c->pin_pwm);
    if (c->pin_pwm == c->pin_sda || c->pin_pwm == c->pin_scl)
        return result(o, BU_FAIL, "pin_conflict", "PWM GPIO%d is also an I2C pin", c->pin_pwm);
    return result(o, BU_PASS, "ok", "PWM on GPIO%d", c->pin_pwm);
}

static bu_status_t step_rails(run_t *r, bu_result_t *o)
{
    // Nothing on the board lets the MCU sense these rails, so the operator measures them.
    static const struct { const char *name, *where; int lo, hi; } rails[] = {
        {"+12V", "J1", 10800, 13200},
        {"+5V", "J2 pin 15", 4750, 5250},
        {"+3V3", "J3 pin 15", 3135, 3465},
    };
    for (size_t i = 0; i < sizeof rails / sizeof rails[0]; i++) {
        char buf[16];
        int mv;
        say(r, "Measure %s at %s to GND, in mV (%d-%d): ", rails[i].name, rails[i].where, rails[i].lo, rails[i].hi);
        if (r->hal->read_line(r->hal->ctx, buf, sizeof buf, PROMPT_TIMEOUT_MS) < 0)
            return result(o, BU_FAIL, "timeout", "no reading for %s", rails[i].name);
        if (!bu_parse_uint(buf, 60000, &mv))
            return result(o, BU_FAIL, "bad_input", "reading for %s is not a whole number of mV", rails[i].name);
        if (mv < rails[i].lo || mv > rails[i].hi)
            return result(o, BU_FAIL, mv < rails[i].lo ? "undervoltage" : "overvoltage", "%s is %d mV, expected %d-%d",
                          rails[i].name, mv, rails[i].lo, rails[i].hi);
    }
    return result(o, BU_PASS, "ok", "12 V, 5 V and 3.3 V in range");
}

static bu_status_t step_gate(run_t *r, bu_result_t *o)
{
    const bu_hal_t *h = r->hal;
    if (!ask_yes(r, "Is the motor DISCONNECTED from J4?"))
        return result(o, BU_FAIL, "not_confirmed", "disconnect the motor and run again");
    h->gate_drive(h->ctx, true);
    h->delay_ms(h->ctx, 1);
    bool high = h->gate_read(h->ctx);
    // Release while the gate is still charged: only R2 can discharge it.
    h->gate_release(h->ctx);
    h->delay_ms(h->ctx, GATE_DISCHARGE_MS);
    bool held = h->gate_read(h->ctx);
    h->gate_drive(h->ctx, false);
    h->delay_ms(h->ctx, 1);
    bool low = !h->gate_read(h->ctx);

    if (!high)
        return result(o, BU_FAIL, "stuck_low", "PWM net does not go high: short to GND?");
    if (!low)
        return result(o, BU_FAIL, "stuck_high", "PWM net does not go low: short to a supply?");
    if (held)
        return result(o, BU_FAIL, "no_pulldown", "gate stays charged when released: check R1 and R2");
    return result(o, BU_PASS, "ok", "gate drives both ways and R2 pulls it low");
}

static bu_status_t step_pwm(run_t *r, bu_result_t *o)
{
    static const int duties[] = {10, 50, 90};
    const bu_hal_t *h = r->hal;
    for (size_t i = 0; i < sizeof duties / sizeof duties[0]; i++) {
        if (!h->pwm_set(h->ctx, duties[i]))
            return result(o, BU_FAIL, "pwm_driver", "PWM driver rejected %d%%", duties[i]);
        h->delay_ms(h->ctx, 2);
        int got = h->pwm_measure_pct(h->ctx);
        if (got < duties[i] - PWM_TOLERANCE_PCT || got > duties[i] + PWM_TOLERANCE_PCT)
            return result(o, BU_FAIL, "duty_error", "set %d%%, measured %d%%", duties[i], got);
    }
    return result(o, BU_PASS, "ok", "10/50/90%% duty measured at the pin");
}

static bu_status_t step_i2c(run_t *r, bu_result_t *o)
{
    const bu_config_t *c = r->cfg;
    const bu_hal_t *h = r->hal;
    const char *why = bu_pin_issue(c, c->pin_sda, false);
    if (why)
        return result(o, BU_FAIL, why, "SDA on GPIO%d is not usable", c->pin_sda);
    why = bu_pin_issue(c, c->pin_scl, false);
    if (why)
        return result(o, BU_FAIL, why, "SCL on GPIO%d is not usable", c->pin_scl);
    if (c->pin_sda == c->pin_scl)
        return result(o, BU_FAIL, "pin_conflict", "SDA and SCL are both GPIO%d", c->pin_sda);
    if (!h->i2c_lines_high(h->ctx))
        return result(o, BU_FAIL, "bus_stuck", "SDA or SCL is held low");

    uint8_t addr[16];
    int n = h->i2c_scan(h->ctx, addr, (int)sizeof addr);
    if (n < 0)
        return result(o, BU_FAIL, "bus_error", "I2C driver error during the scan");
    if (n == 0)
        return result(o, BU_SKIP, "no_device", "bus idles high, but nothing is plugged into J5");
    return result(o, BU_PASS, "ok", "%d device(s), first at 0x%02x", n, addr[0]);
}

static bu_status_t step_ramp(run_t *r, bu_result_t *o)
{
    const bu_config_t *c = r->cfg;
    const bu_hal_t *h = r->hal;
    char buf[16];
    int peak = 0, duty = 0;

    say(r, "Connect the motor to J4 through an ammeter and secure it. It WILL spin.\n"
           "Type ARM to start, anything else to skip: ");
    if (h->read_line(h->ctx, buf, sizeof buf, PROMPT_TIMEOUT_MS) < 0 || strcmp(buf, "ARM") != 0)
        return result(o, BU_SKIP, "not_armed", "load ramp not started");

    while (duty < c->max_duty_pct) {
        int target = duty + c->duty_step_pct;
        if (target > c->max_duty_pct)
            target = c->max_duty_pct;
        while (duty < target) {
            if (!h->pwm_set(h->ctx, ++duty))
                return result(o, BU_FAIL, "pwm_driver", "PWM driver rejected %d%%", duty);
            h->delay_ms(h->ctx, 20);
        }
        int ma;
        say(r, "Duty %d%%. Motor current in mA (anything else stops, %us limit): ", duty,
            (unsigned)(c->reply_timeout_ms / 1000));
        if (h->read_line(h->ctx, buf, sizeof buf, c->reply_timeout_ms) < 0)
            return result(o, BU_FAIL, "timeout", "no reading at %d%%: motor stopped", duty);
        if (!bu_parse_uint(buf, 100000, &ma))
            return result(o, BU_FAIL, "stopped", "stopped by the operator at %d%%", duty);
        if (ma > c->max_current_ma)
            return result(o, BU_FAIL, "overcurrent", "%d mA at %d%%, limit is %d mA", ma, duty, c->max_current_ma);
        if (ma > peak)
            peak = ma;
    }
    if (peak < MIN_LOAD_MA)
        return result(o, BU_FAIL, "no_load", "no motor current up to %d%%: check J4, Q1, D3", duty);
    return result(o, BU_PASS, "ok", "reached %d%%, peak %d mA", duty, peak);
}

#define DEP(s) (1u << (s))
static const struct {
    const char *name;
    unsigned deps; // each must be PASS
    bu_status_t (*run)(run_t *, bu_result_t *);
} steps[BU_STEP_COUNT] = {
    [BU_BOOT] = {"boot", 0, step_boot},
    [BU_PINS] = {"pins", 0, step_pins},
    [BU_RAILS] = {"rails", 0, step_rails},
    [BU_GATE] = {"gate", DEP(BU_PINS) | DEP(BU_RAILS), step_gate},
    [BU_PWM] = {"pwm", DEP(BU_GATE), step_pwm},
    [BU_I2C] = {"i2c", DEP(BU_RAILS), step_i2c},
    [BU_RAMP] = {"ramp", DEP(BU_BOOT) | DEP(BU_PWM), step_ramp},
};

const char *bu_step_name(bu_step_t s) { return steps[s].name; }

bool bu_run(const bu_config_t *cfg, const bu_hal_t *hal, bu_result_t results[BU_STEP_COUNT])
{
    static const char *const status[] = {"NOT_RUN", "PASS", "FAIL", "SKIP", "BLOCKED"};
    run_t r = {cfg, hal, results, bu_pin_issue(cfg, cfg->pin_pwm, true) == NULL};
    bool failed = false, skipped = false;

    motor_off(&r);
    memset(results, 0, sizeof(bu_result_t) * BU_STEP_COUNT);
    for (int i = 0; i < BU_STEP_COUNT; i++) {
        bu_result_t *o = &results[i];
        const char *blocker = NULL;
        for (int d = 0; d < i && !blocker; d++)
            if ((steps[i].deps & DEP(d)) && results[d].status != BU_PASS)
                blocker = steps[d].name;
        if (blocker) {
            result(o, BU_BLOCKED, "dependency", "needs step %s to pass", blocker);
        } else {
            steps[i].run(&r, o);
            motor_off(&r); // whatever path the step returned through
        }
        failed |= o->status == BU_FAIL || o->status == BU_BLOCKED;
        skipped |= o->status == BU_SKIP;
        say(&r, "\nBRINGUP step=%s result=%s code=%s detail=\"%s\"\n", steps[i].name, status[o->status], o->code,
            o->detail);
    }
    say(&r, "BRINGUP verdict=%s\n", failed ? "FAIL" : skipped ? "INCOMPLETE" : "PASS");
    return !failed && !skipped;
}
