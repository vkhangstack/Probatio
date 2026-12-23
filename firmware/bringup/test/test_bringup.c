// Host tests: the real sequence against a simulated board. Run with `make fw-test`.
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "bringup.h"

typedef struct {
    bu_reset_t reset;
    const char *in[24]; // NULL = timeout
    int next;
    bool no_pulldown, short_gnd, short_vcc, i2c_low;
    int pwm_error, pwm_fail_at, i2c_count;
    bool driven, level, was_high;
    int duty, max_duty, gate_calls;
    int last_gpio, last_pull, pin_level;
    char log[8192];
} sim_t;

static bu_reset_t f_reset(void *c) { return ((sim_t *)c)->reset; }
static void f_delay(void *c, uint32_t ms) { (void)c; (void)ms; }
static void f_print(void *c, const char *t)
{
    sim_t *s = c;
    strncat(s->log, t, sizeof s->log - strlen(s->log) - 1);
}
static int f_line(void *c, char *b, size_t n, uint32_t ms)
{
    sim_t *s = c;
    (void)ms;
    const char *l = s->next < 24 ? s->in[s->next++] : NULL;
    if (!l)
        return -1;
    snprintf(b, n, "%s", l);
    return (int)strlen(b);
}
static void f_drive(void *c, bool h)
{
    sim_t *s = c;
    s->gate_calls++;
    s->driven = true;
    s->level = s->was_high = h;
    s->duty = 0;
}
static void f_release(void *c) { ((sim_t *)c)->driven = false; }
static bool f_read(void *c)
{
    sim_t *s = c;
    if (s->short_gnd) return false;
    if (s->short_vcc) return true;
    return s->driven ? s->level : s->no_pulldown && s->was_high;
}
static bool f_pwm(void *c, int d)
{
    sim_t *s = c;
    s->gate_calls++;
    if (s->pwm_fail_at && d >= s->pwm_fail_at) return false;
    s->duty = d;
    if (d > s->max_duty) s->max_duty = d;
    return true;
}
static int f_meas(void *c) { return ((sim_t *)c)->duty + ((sim_t *)c)->pwm_error; }
static bool f_i2c_high(void *c) { return !((sim_t *)c)->i2c_low; }
static int f_scan(void *c, uint8_t *a, int m)
{
    sim_t *s = c;
    for (int i = 0; i < s->i2c_count && i < m; i++) a[i] = 0x68 + i;
    return s->i2c_count;
}

static int f_pout(void *c, int g, bool l) { sim_t *s = c; s->last_gpio = g; s->pin_level = l; return s->short_gnd ? 0 : l; }
static int f_pin(void *c, int g, int pull) { sim_t *s = c; s->last_gpio = g; s->last_pull = pull; return pull == BU_PULL_UP; }
static int f_adc(void *c, int g) { (void)c; return g >= 32 ? 1234 : -1; }

static int checks, failures;
#define CHECK(x) (checks++, (x) ? (void)0 : (failures++, (void)printf("FAIL %s:%d %s\n", __func__, __LINE__, #x)))

static const bu_config_t REWORK = {25, 22, 21, 1, 3, 50, 10, 1000, 30000};
#define RAILS "12000", "5010", "3300"
#define GOOD RAILS, "yes", "ARM", "100", "200", "300", "400", "500"

static bu_result_t R[BU_STEP_COUNT];
static bool run(const bu_config_t *cfg, sim_t *s)
{
    bu_hal_t h = {s, f_reset, f_delay, f_print, f_line, f_drive, f_release, f_read, f_pwm, f_meas, f_i2c_high, f_scan,
                  NULL, NULL, NULL};
    s->was_high = true;
    bool ok = bu_run(cfg, &h, R);
    CHECK(s->duty == 0); // the motor is off after every run, whatever happened
    CHECK(s->gate_calls == 0 || (s->driven && !s->level));
    return ok;
}
static bool is(bu_step_t st, bu_status_t want, const char *code)
{
    return R[st].status == want && strcmp(R[st].code, code) == 0;
}

static void test_good_board(void)
{
    sim_t s = {.in = {GOOD}, .i2c_count = 1};
    CHECK(run(&REWORK, &s));
    CHECK(s.max_duty == 90); // only the PWM step, with the motor disconnected
    CHECK(strstr(s.log, "BRINGUP verdict=PASS"));
    CHECK(strstr(R[BU_RAMP].detail, "peak 500 mA"));
}
static void test_board_as_built(void)
{
    bu_config_t c = REWORK;
    c.pin_pwm = 35;
    c.pin_scl = 1;
    sim_t s = {.in = {GOOD}, .i2c_count = 1};
    CHECK(!run(&c, &s));
    CHECK(is(BU_PINS, BU_FAIL, "input_only"));
    CHECK(is(BU_RAILS, BU_PASS, "ok"));
    CHECK(is(BU_GATE, BU_BLOCKED, "dependency"));
    CHECK(is(BU_I2C, BU_FAIL, "console_pin"));
    CHECK(is(BU_RAMP, BU_BLOCKED, "dependency"));
    CHECK(s.gate_calls == 0); // never touches a pin that cannot drive
}
static void test_rails(void)
{
    static const struct { const char *in[3], *code; } t[] = {
        {{"10799"}, "undervoltage"}, {{"13201"}, "overvoltage"}, {{"12000", "5251"}, "overvoltage"},
        {{"12000", "5000", "3134"}, "undervoltage"}, {{"12V"}, "bad_input"}, {{NULL}, "timeout"},
    };
    for (size_t i = 0; i < sizeof t / sizeof *t; i++) {
        sim_t s = {.in = {t[i].in[0], t[i].in[1], t[i].in[2]}};
        CHECK(!run(&REWORK, &s));
        CHECK(is(BU_RAILS, BU_FAIL, t[i].code));
        CHECK(R[BU_GATE].status == BU_BLOCKED && R[BU_RAMP].status == BU_BLOCKED);
        CHECK(s.max_duty == 0);
    }
}
static void test_gate_faults(void)
{
    sim_t a = {.in = {GOOD}, .short_gnd = true}, b = {.in = {GOOD}, .short_vcc = true},
          c = {.in = {GOOD}, .no_pulldown = true}, d = {.in = {RAILS, "no"}};
    run(&REWORK, &a); CHECK(is(BU_GATE, BU_FAIL, "stuck_low"));
    run(&REWORK, &b); CHECK(is(BU_GATE, BU_FAIL, "stuck_high"));
    run(&REWORK, &c); CHECK(is(BU_GATE, BU_FAIL, "no_pulldown"));
    run(&REWORK, &d); CHECK(is(BU_GATE, BU_FAIL, "not_confirmed"));
    CHECK(d.max_duty == 0 && R[BU_RAMP].status == BU_BLOCKED);
}
static void test_pwm_error(void)
{
    sim_t s = {.in = {GOOD}, .pwm_error = 6};
    CHECK(!run(&REWORK, &s));
    CHECK(is(BU_PWM, BU_FAIL, "duty_error") && R[BU_RAMP].status == BU_BLOCKED);
}
static void test_i2c(void)
{
    sim_t none = {.in = {GOOD}}, low = {.in = {GOOD}, .i2c_low = true}, err = {.in = {GOOD}, .i2c_count = -1};
    CHECK(!run(&REWORK, &none));
    CHECK(is(BU_I2C, BU_SKIP, "no_device") && R[BU_RAMP].status == BU_PASS);
    CHECK(strstr(none.log, "verdict=INCOMPLETE"));
    run(&REWORK, &low); CHECK(is(BU_I2C, BU_FAIL, "bus_stuck"));
    run(&REWORK, &err); CHECK(is(BU_I2C, BU_FAIL, "bus_error"));
}
static void test_ramp_stops(void)
{
    static const struct { const char *arm, *i1, *i2; bu_status_t st; const char *code; } t[] = {
        {"ARM", "1000", "1001", BU_FAIL, "overcurrent"}, {"ARM", "100", NULL, BU_FAIL, "timeout"},
        {"ARM", "100", "s", BU_FAIL, "stopped"}, {"ARM", "100", "-5", BU_FAIL, "stopped"},
        {"ARM", "100", "", BU_FAIL, "stopped"},
        {"arm", "100", "100", BU_SKIP, "not_armed"}, {NULL, "100", "100", BU_SKIP, "not_armed"},
    };
    for (size_t i = 0; i < sizeof t / sizeof *t; i++) {
        sim_t s = {.in = {RAILS, "yes", t[i].arm, t[i].i1, t[i].i2, "100", "100", "100"}, .i2c_count = 1};
        CHECK(!run(&REWORK, &s));
        CHECK(is(BU_RAMP, t[i].st, t[i].code));
    }
    sim_t s = {.in = {RAILS, "yes", "ARM", "0", "0", "0", "0", "0"}, .i2c_count = 1};
    CHECK(!run(&REWORK, &s));
    CHECK(is(BU_RAMP, BU_FAIL, "no_load"));
}
static void test_ramp_never_exceeds_max(void)
{
    bu_config_t c = REWORK;
    c.max_duty_pct = 95;
    c.duty_step_pct = 25;
    sim_t s = {.in = {GOOD}, .i2c_count = 1};
    CHECK(run(&c, &s));
    CHECK(s.max_duty == 95);
    sim_t f = {.in = {GOOD}, .i2c_count = 1, .pwm_fail_at = 93};
    CHECK(!run(&c, &f));
    CHECK(is(BU_RAMP, BU_FAIL, "pwm_driver"));
}
static void test_bad_reset_blocks_motor(void)
{
    static const char *code[] = {"", "brownout", "watchdog", "panic"};
    for (int i = 1; i <= 3; i++) {
        sim_t s = {.in = {GOOD}, .i2c_count = 1, .reset = (bu_reset_t)i};
        CHECK(!run(&REWORK, &s));
        CHECK(is(BU_BOOT, BU_FAIL, code[i]) && R[BU_RAMP].status == BU_BLOCKED);
    }
}
static void test_parse_and_pins(void)
{
    int v = -1;
    CHECK(bu_parse_uint("0", 10, &v) && v == 0);
    CHECK(bu_parse_uint("10", 10, &v) && v == 10);
    CHECK(!bu_parse_uint("", 10, &v) && !bu_parse_uint("11", 10, &v) && !bu_parse_uint("1 ", 10, &v));
    CHECK(!bu_parse_uint("99999999999999999999999", 100000, &v));
    CHECK(!bu_pin_issue(&REWORK, 25, true) && !bu_pin_issue(&REWORK, 33, true));
    CHECK(bu_pin_issue(&REWORK, 34, true) && bu_pin_issue(&REWORK, 6, false) && bu_pin_issue(&REWORK, 40, false));
    CHECK(bu_pin_issue(&REWORK, 12, true) && !bu_pin_issue(&REWORK, 12, false));
    CHECK(bu_pin_issue(&REWORK, -1, true) && bu_pin_issue(&REWORK, 3, false));
    bu_config_t c = REWORK;
    c.pin_sda = 25;
    sim_t s = {.in = {GOOD}};
    run(&c, &s);
    CHECK(is(BU_PINS, BU_FAIL, "pin_conflict"));
}

static bu_hal_t cmd_hal(sim_t *s)
{
    return (bu_hal_t){s, f_reset, f_delay, f_print, f_line, f_drive, f_release, f_read, f_pwm, f_meas, f_i2c_high, f_scan,
                      f_pout, f_pin, f_adc};
}
static char OUT[160];
static const char *ex(bu_cmd_t *c, const char *line)
{
    bu_cmd_exec(c, line, OUT, sizeof OUT);
    return OUT;
}
#define REPLY(c, line, want) CHECK(strncmp(ex(c, line), want, strlen(want)) == 0)

static void test_cmd_motor_safety(void)
{
    sim_t s = {.i2c_count = 1};
    bu_hal_t h = cmd_hal(&s);
    bu_cmd_t c;
    bu_cmd_init(&c, &REWORK, &h);
    CHECK(s.driven && !s.level); // motor off on entry

    REPLY(&c, "PWM 30", "ERR not_armed");
    REPLY(&c, "GPIO 25 OUT 1", "ERR not_armed");
    CHECK(s.duty == 0 && !s.level);
    REPLY(&c, "PWM 0", "OK PWM 0"); // turning off never needs ARM
    REPLY(&c, "arm", "OK ARMED");
    REPLY(&c, "PWM 51", "ERR over_limit");
    REPLY(&c, "GPIO 25 OUT 1", "ERR over_limit"); // 100% on is above the 50% limit
    REPLY(&c, "PWM 30", "OK PWM 30 measured=30");
    CHECK(s.duty == 30 && c.duty == 30);
    REPLY(&c, "PING", "OK PONG armed=1 duty=30");
    REPLY(&c, "GPIO 25 IN UP", "ERR motor_pin");
    bu_cmd_idle(&c); // client went quiet
    CHECK(s.duty == 0 && s.driven && !s.level && !c.armed);
    REPLY(&c, "PWM 10", "ERR not_armed");

    REPLY(&c, "ARM", "OK");
    REPLY(&c, "PWM 20", "OK");
    REPLY(&c, "OFF", "OK OFF");
    CHECK(s.duty == 0 && !c.armed);
    REPLY(&c, "GPIO 25 IN", "OK GPIO 25 IN=0"); // released: R2 holds the gate low

    bu_config_t full = REWORK;
    full.max_duty_pct = 100;
    bu_cmd_init(&c, &full, &h);
    REPLY(&c, "ARM", "OK");
    REPLY(&c, "GPIO 25 OUT 1", "OK GPIO 25 OUT 1 read=1");
    CHECK(c.duty == 100);

    bu_config_t asbuilt = REWORK;
    asbuilt.pin_pwm = 35;
    bu_cmd_init(&c, &asbuilt, &h);
    REPLY(&c, "ARM", "ERR input_only");
    REPLY(&c, "PWM 10", "ERR input_only");
    REPLY(&c, "GPIO 35 IN", "OK GPIO 35 IN=0"); // reading an input-only pin is fine
}

static void test_cmd_pins(void)
{
    sim_t s = {.i2c_count = 2};
    bu_hal_t h = cmd_hal(&s);
    bu_cmd_t c;
    bu_cmd_init(&c, &REWORK, &h);
    REPLY(&c, "GPIO 4 OUT 1", "OK GPIO 4 OUT 1 read=1");
    CHECK(s.last_gpio == 4 && s.pin_level == 1);
    REPLY(&c, "gpio 4 in up", "OK GPIO 4 IN=1");
    CHECK(s.last_pull == BU_PULL_UP);
    REPLY(&c, "GPIO 4 IN DOWN", "OK GPIO 4 IN=0");
    REPLY(&c, "GPIO 4 IN SIDEWAYS", "ERR usage");
    REPLY(&c, "GPIO 34 OUT 1", "ERR input_only");
    REPLY(&c, "GPIO 34 IN UP", "ERR no_pull");
    REPLY(&c, "GPIO 1 OUT 1", "ERR console_pin");
    REPLY(&c, "GPIO 3 IN", "ERR console_pin");
    REPLY(&c, "GPIO 7 IN", "ERR flash_pin");
    REPLY(&c, "GPIO 24 IN", "ERR no_such_gpio");
    REPLY(&c, "GPIO 40 IN", "ERR usage");
    REPLY(&c, "GPIO 4 OUT 2", "ERR usage");
    REPLY(&c, "ADC 34", "OK ADC 34 mv=1234");
    REPLY(&c, "ADC 4", "ERR not_adc");
    REPLY(&c, "ADC 25", "ERR motor_pin");
    REPLY(&c, "I2C SCAN", "OK I2C 0x68 0x69");
    s.i2c_count = 0;
    REPLY(&c, "I2C SCAN", "OK I2C none");
    s.i2c_low = true;
    REPLY(&c, "I2C SCAN", "ERR bus_stuck");
    REPLY(&c, "", "ERR empty");
    REPLY(&c, "DANCE", "ERR unknown_command");
    REPLY(&c, "INFO", "OK version=1 pwm=25 sda=22 scl=21 max_duty=50");
    s.short_gnd = true;
    REPLY(&c, "GPIO 4 OUT 1", "OK GPIO 4 OUT 1 read=0"); // a short shows as a read-back mismatch
    CHECK(s.duty == 0);
}

static void test_cmd_loop_idle(void)
{
    // NULL is a read timeout: the client went quiet.
    sim_t s = {.in = {"ARM", "PWM 40", NULL, "PING", "ARM", "PWM 10", "", NULL, NULL}};
    bu_hal_t h = cmd_hal(&s);
    bu_cmd_t c;
    bu_cmd_init(&c, &REWORK, &h);
    bu_cmd_poll(&c);
    bu_cmd_poll(&c);
    CHECK(s.duty == 40 && c.armed);
    bu_cmd_poll(&c); // timeout
    CHECK(s.duty == 0 && !c.armed && s.driven && !s.level);
    CHECK(strstr(s.log, "EVENT off reason=idle"));
    bu_cmd_poll(&c);
    CHECK(strstr(s.log, "OK PONG armed=0 duty=0"));
    bu_cmd_poll(&c);
    bu_cmd_poll(&c);
    CHECK(s.duty == 10);
    bu_cmd_poll(&c); // Enter alone
    CHECK(s.duty == 0 && !c.armed);
    char *last = strstr(s.log, "EVENT");
    bu_cmd_poll(&c); // a timeout while disarmed prints nothing
    CHECK(strstr(last + 1, "EVENT") == NULL);
}

int main(void)
{
    test_good_board();
    test_board_as_built();
    test_rails();
    test_gate_faults();
    test_pwm_error();
    test_i2c();
    test_ramp_stops();
    test_ramp_never_exceeds_max();
    test_bad_reset_blocks_motor();
    test_parse_and_pins();
    test_cmd_motor_safety();
    test_cmd_pins();
    test_cmd_loop_idle();
    printf("%d checks, %d failures\n", checks, failures);
    return failures ? EXIT_FAILURE : EXIT_SUCCESS;
}
