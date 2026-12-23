// Command mode: drive and read single pins on the real board from a host (Probatio's web UI or a terminal).
#include <ctype.h>
#include <stdarg.h>
#include <stdio.h>
#include <string.h>

#include "bringup.h"

static void reply(char *out, size_t size, const char *fmt, ...) __attribute__((format(printf, 3, 4)));
static void reply(char *out, size_t size, const char *fmt, ...)
{
    va_list ap;
    va_start(ap, fmt);
    vsnprintf(out, size, fmt, ap);
    va_end(ap);
}

static void motor_off(bu_cmd_t *c)
{
    if (!bu_pin_issue(c->cfg, c->cfg->pin_pwm, true))
        c->hal->gate_drive(c->hal->ctx, false);
    c->duty = 0;
}

void bu_cmd_init(bu_cmd_t *c, const bu_config_t *cfg, const bu_hal_t *hal)
{
    *c = (bu_cmd_t){.cfg = cfg, .hal = hal};
    motor_off(c);
}

void bu_cmd_idle(bu_cmd_t *c)
{
    motor_off(c);
    c->armed = false;
}

// Splits line into upper-case words. Returns the count.
static int words(const char *line, char buf[64], char *w[6])
{
    int n = 0;
    size_t i = 0;
    for (; *line && i + 1 < 64; line++)
        buf[i++] = (char)toupper((unsigned char)*line);
    buf[i] = 0;
    for (char *p = strtok(buf, " \t"); p && n < 6; p = strtok(NULL, " \t"))
        w[n++] = p;
    return n;
}

void bu_cmd_exec(bu_cmd_t *c, const char *line, char *out, size_t size)
{
    const bu_config_t *cfg = c->cfg;
    const bu_hal_t *h = c->hal;
    const int motor = cfg->pin_pwm;
    const bool motor_ok = bu_pin_issue(cfg, motor, true) == NULL;
    char buf[64], *w[6];
    int n = words(line, buf, w), g = -1, v = 0;

    if (n == 0) {
        reply(out, size, "ERR empty type HELP");
        return;
    }
    const char *cmd = w[0];
    if (!strcmp(cmd, "PING")) {
        reply(out, size, "OK PONG armed=%d duty=%d", c->armed, c->duty);
    } else if (!strcmp(cmd, "HELP")) {
        reply(out, size, "OK PING INFO ARM DISARM OFF | GPIO <n> OUT 0|1 | GPIO <n> IN [NONE|UP|DOWN] | PWM <%%> | ADC <n> | I2C SCAN");
    } else if (!strcmp(cmd, "INFO")) {
        reply(out, size, "OK version=%d pwm=%d sda=%d scl=%d max_duty=%d idle_ms=%u", BU_CMD_VERSION, motor, cfg->pin_sda,
              cfg->pin_scl, cfg->max_duty_pct, BU_CMD_IDLE_MS);
    } else if (!strcmp(cmd, "ARM")) {
        if (!motor_ok) {
            reply(out, size, "ERR %s motor gate GPIO%d cannot drive", bu_pin_issue(cfg, motor, true), motor);
            return;
        }
        c->armed = true;
        reply(out, size, "OK ARMED idle_ms=%u", BU_CMD_IDLE_MS);
    } else if (!strcmp(cmd, "DISARM") || !strcmp(cmd, "OFF")) {
        bu_cmd_idle(c);
        reply(out, size, "OK OFF");
    } else if (!strcmp(cmd, "PWM")) {
        if (n != 2 || !bu_parse_uint(w[1], 100, &v)) {
            reply(out, size, "ERR usage PWM <0-100>");
        } else if (!motor_ok) {
            reply(out, size, "ERR %s motor gate GPIO%d cannot drive", bu_pin_issue(cfg, motor, true), motor);
        } else if (v == 0) {
            motor_off(c);
            reply(out, size, "OK PWM 0");
        } else if (!c->armed) {
            reply(out, size, "ERR not_armed send ARM first");
        } else if (v > cfg->max_duty_pct) {
            reply(out, size, "ERR over_limit max duty is %d%%", cfg->max_duty_pct);
        } else if (!h->pwm_set(h->ctx, v)) {
            motor_off(c);
            reply(out, size, "ERR pwm_driver PWM driver rejected %d%%", v);
        } else {
            c->duty = v;
            h->delay_ms(h->ctx, 2);
            reply(out, size, "OK PWM %d measured=%d", v, h->pwm_measure_pct(h->ctx));
        }
    } else if (!strcmp(cmd, "I2C")) {
        const char *why = bu_pin_issue(cfg, cfg->pin_sda, false);
        if (!why)
            why = bu_pin_issue(cfg, cfg->pin_scl, false);
        if (n != 2 || strcmp(w[1], "SCAN")) {
            reply(out, size, "ERR usage I2C SCAN");
        } else if (why || cfg->pin_sda == motor || cfg->pin_scl == motor) {
            reply(out, size, "ERR %s I2C on GPIO%d/%d is not usable", why ? why : "pin_conflict", cfg->pin_sda, cfg->pin_scl);
        } else if (!h->i2c_lines_high(h->ctx)) {
            reply(out, size, "ERR bus_stuck SDA or SCL is held low");
        } else {
            uint8_t a[16];
            int k = h->i2c_scan(h->ctx, a, (int)sizeof a);
            if (k < 0) {
                reply(out, size, "ERR bus_error I2C driver error");
                return;
            }
            int len = snprintf(out, size, "OK I2C");
            for (int i = 0; i < k && len > 0 && (size_t)len < size; i++)
                len += snprintf(out + len, size - (size_t)len, " 0x%02x", a[i]);
            if (k == 0)
                snprintf(out + len, size - (size_t)len, " none");
        }
    } else if (!strcmp(cmd, "GPIO") || !strcmp(cmd, "ADC")) {
        bool is_adc = !strcmp(cmd, "ADC");
        if (n < 2 || !bu_parse_uint(w[1], 39, &g)) {
            reply(out, size, "ERR usage %s", is_adc ? "ADC <gpio>" : "GPIO <n> OUT 0|1 | GPIO <n> IN [NONE|UP|DOWN]");
            return;
        }
        bool out_mode = !is_adc && n >= 3 && !strcmp(w[2], "OUT");
        const char *why = bu_pin_issue(cfg, g, false);
        // Reading an input-only pin is what it is for.
        if (why && !(strcmp(why, "input_only") == 0 && !out_mode)) {
            reply(out, size, "ERR %s GPIO%d is not available", why, g);
            return;
        }
        if (is_adc) {
            if (n != 2) {
                reply(out, size, "ERR usage ADC <gpio>");
            } else if (g == motor) {
                reply(out, size, "ERR motor_pin use PWM or GPIO for the motor gate");
            } else {
                int mv = h->adc_mv(h->ctx, g);
                if (mv == -1)
                    reply(out, size, "ERR not_adc GPIO%d is not an ADC1 pin (GPIO32-39)", g);
                else if (mv < 0)
                    reply(out, size, "ERR adc_driver ADC read failed");
                else
                    reply(out, size, "OK ADC %d mv=%d", g, mv);
            }
        } else if (out_mode) {
            if (n != 4 || !bu_parse_uint(w[3], 1, &v)) {
                reply(out, size, "ERR usage GPIO <n> OUT 0|1");
            } else if (g == motor) {
                if (v && !c->armed) {
                    reply(out, size, "ERR not_armed send ARM first");
                    return;
                }
                if (v && cfg->max_duty_pct < 100) {
                    reply(out, size, "ERR over_limit steady on is 100%%, max duty is %d%%: use PWM", cfg->max_duty_pct);
                    return;
                }
                h->gate_drive(h->ctx, v);
                c->duty = v ? 100 : 0;
                h->delay_ms(h->ctx, 1);
                reply(out, size, "OK GPIO %d OUT %d read=%d", g, v, h->gate_read(h->ctx));
            } else {
                reply(out, size, "OK GPIO %d OUT %d read=%d", g, v, h->pin_output(h->ctx, g, v));
            }
        } else if (n >= 3 && strcmp(w[2], "IN")) {
            reply(out, size, "ERR usage GPIO <n> OUT 0|1 | GPIO <n> IN [NONE|UP|DOWN]");
        } else {
            int pull = BU_PULL_NONE;
            if (n == 4 && !strcmp(w[3], "UP"))
                pull = BU_PULL_UP;
            else if (n == 4 && !strcmp(w[3], "DOWN"))
                pull = BU_PULL_DOWN;
            else if (n == 4 && strcmp(w[3], "NONE")) {
                reply(out, size, "ERR usage GPIO <n> IN [NONE|UP|DOWN]");
                return;
            } else if (n > 4) {
                reply(out, size, "ERR usage GPIO <n> IN [NONE|UP|DOWN]");
                return;
            }
            if (pull != BU_PULL_NONE && g >= 34) {
                reply(out, size, "ERR no_pull GPIO34-39 have no internal pull resistors");
            } else if (g == motor) {
                if (pull != BU_PULL_NONE) {
                    reply(out, size, "ERR motor_pin a pull would partly turn on the gate");
                    return;
                }
                // Released: only R2 holds the gate, which is how the board sits with the ESP32 in reset.
                h->gate_release(h->ctx);
                c->duty = 0;
                h->delay_ms(h->ctx, 5);
                reply(out, size, "OK GPIO %d IN=%d", g, h->gate_read(h->ctx));
            } else {
                int lv = h->pin_input(h->ctx, g, pull);
                if (lv < 0)
                    reply(out, size, "ERR gpio_driver GPIO%d could not be read", g);
                else
                    reply(out, size, "OK GPIO %d IN=%d", g, lv);
            }
        }
    } else {
        reply(out, size, "ERR unknown_command type HELP");
    }
}

void bu_cmd_poll(bu_cmd_t *c)
{
    const bu_hal_t *hal = c->hal;
    char line[64], out[160];
    hal->print(hal->ctx, "cmd> ");
    int n = hal->read_line(hal->ctx, line, sizeof line, c->armed || c->duty ? BU_CMD_IDLE_MS : 60000u);
    if (n < 0) {
        if (c->armed || c->duty) {
            bu_cmd_idle(c);
            hal->print(hal->ctx, "\nEVENT off reason=idle\n");
        }
        return;
    }
    if (n == 0) { // Enter alone stops the motor, as in the bring-up ramp
        if (c->duty) {
            bu_cmd_idle(c);
            hal->print(hal->ctx, "OK OFF\n");
        }
        return;
    }
    bu_cmd_exec(c, line, out, sizeof out);
    hal->print(hal->ctx, out);
    hal->print(hal->ctx, "\n");
}

void bu_cmd_loop(const bu_config_t *cfg, const bu_hal_t *hal)
{
    bu_cmd_t c;
    bu_cmd_init(&c, cfg, hal);
    hal->print(hal->ctx, "CMD ready, type HELP\n");
    for (;;)
        bu_cmd_poll(&c);
}
