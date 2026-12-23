// Board bring-up sequence. No ESP-IDF dependency, so it also runs in host tests.
#pragma once
#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>

typedef enum { BU_BOOT, BU_PINS, BU_RAILS, BU_GATE, BU_PWM, BU_I2C, BU_RAMP, BU_STEP_COUNT } bu_step_t;

// BLOCKED: a step it depends on did not pass, so it was not run.
typedef enum { BU_NOT_RUN, BU_PASS, BU_FAIL, BU_SKIP, BU_BLOCKED } bu_status_t;

typedef enum { BU_RESET_NORMAL, BU_RESET_BROWNOUT, BU_RESET_WATCHDOG, BU_RESET_PANIC } bu_reset_t;

typedef struct {
    int pin_pwm, pin_sda, pin_scl, pin_console_tx, pin_console_rx;
    int max_duty_pct, duty_step_pct;
    int max_current_ma;
    uint32_t reply_timeout_ms;
} bu_config_t;

typedef struct {
    bu_status_t status;
    const char *code; // stable, machine-readable
    char detail[112];
} bu_result_t;

typedef struct {
    void *ctx;
    bu_reset_t (*reset_reason)(void *ctx);
    void (*delay_ms)(void *ctx, uint32_t ms);
    void (*print)(void *ctx, const char *text);
    // Returns the line length, or -1 on timeout.
    int (*read_line)(void *ctx, char *buf, size_t size, uint32_t timeout_ms);

    void (*gate_drive)(void *ctx, bool high); // push-pull; also detaches PWM
    void (*gate_release)(void *ctx);          // high impedance, no internal pulls
    bool (*gate_read)(void *ctx);
    bool (*pwm_set)(void *ctx, int duty_pct);
    int (*pwm_measure_pct)(void *ctx);        // measured high time at the pin

    bool (*i2c_lines_high)(void *ctx);        // idle level with pull-ups on
    int (*i2c_scan)(void *ctx, uint8_t *addrs, int max); // count, or -1 on bus error

    // Command mode, for any GPIO other than the motor gate (which uses gate_* and pwm_*).
    int (*pin_output)(void *ctx, int gpio, bool level); // returns the level read back at the pin
    int (*pin_input)(void *ctx, int gpio, int pull);    // BU_PULL_*; returns the level, -1 on error
    int (*adc_mv)(void *ctx, int gpio);                 // -1: not an ADC1 pin, -2: driver error
} bu_hal_t;

enum { BU_PULL_NONE, BU_PULL_UP, BU_PULL_DOWN };

// NULL if the ESP32 GPIO is usable, otherwise a short reason code.
const char *bu_pin_issue(const bu_config_t *cfg, int gpio, bool motor_output);

// Strict decimal parse: the whole line must be a number from 0 to max.
bool bu_parse_uint(const char *s, int max, int *out);

const char *bu_step_name(bu_step_t s);

// Runs every step in order and returns true only if the board passed.
// The motor output is off when this returns.
bool bu_run(const bu_config_t *cfg, const bu_hal_t *hal, bu_result_t results[BU_STEP_COUNT]);

// ---------- command mode ----------
//
// One command per line, one reply line per command, starting with "OK " or "ERR <code> ":
//   PING | HELP | INFO | ARM | DISARM | OFF
//   GPIO <n> OUT 0|1 | GPIO <n> IN [NONE|UP|DOWN] | PWM <duty%> | ADC <n> | I2C SCAN
// The motor gate (cfg->pin_pwm) can only be turned on after ARM. ARM lapses, and the motor turns off,
// when no command arrives for BU_CMD_IDLE_MS: a client keeps it alive with PING.

#define BU_CMD_IDLE_MS 3000u
#define BU_CMD_VERSION 1

typedef struct {
    const bu_config_t *cfg;
    const bu_hal_t *hal;
    bool armed;
    int duty;        // motor gate duty now, 0-100
} bu_cmd_t;

void bu_cmd_init(bu_cmd_t *c, const bu_config_t *cfg, const bu_hal_t *hal);

// Runs one command line and writes the reply (no newline) to out.
void bu_cmd_exec(bu_cmd_t *c, const char *line, char *out, size_t size);

// Turns the motor off and disarms. Called when the client goes quiet.
void bu_cmd_idle(bu_cmd_t *c);

// Prompts, reads one line and answers it. On a timeout while armed, turns the motor off.
void bu_cmd_poll(bu_cmd_t *c);

// Reads and answers commands forever. Prints "EVENT off reason=idle" when an armed client goes quiet.
void bu_cmd_loop(const bu_config_t *cfg, const bu_hal_t *hal);
