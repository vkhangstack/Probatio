#include "hal_esp32.h"

#include <stdio.h>
#include <string.h>

#include "driver/gpio.h"
#include "driver/i2c_master.h"
#include "driver/ledc.h"
#include "driver/uart.h"
#include "esp_adc/adc_cali.h"
#include "esp_adc/adc_cali_scheme.h"
#include "esp_adc/adc_oneshot.h"
#include "esp_check.h"
#include "esp_rom_gpio.h"
#include "esp_rom_sys.h"
#include "esp_system.h"
#include "esp_task_wdt.h"
#include "esp_timer.h"
#include "freertos/FreeRTOS.h"
#include "freertos/task.h"
#include "sdkconfig.h"
#include "soc/gpio_sig_map.h"

#define CONSOLE CONFIG_ESP_CONSOLE_UART_NUM
#define DUTY_BITS LEDC_TIMER_10_BIT

static bu_config_t s_cfg;

static bu_reset_t reset_reason(void *ctx)
{
    switch (esp_reset_reason()) {
    case ESP_RST_BROWNOUT: return BU_RESET_BROWNOUT;
    case ESP_RST_INT_WDT:
    case ESP_RST_TASK_WDT:
    case ESP_RST_WDT: return BU_RESET_WATCHDOG;
    case ESP_RST_PANIC: return BU_RESET_PANIC;
    default: return BU_RESET_NORMAL;
    }
}

static void delay_ms(void *ctx, uint32_t ms)
{
    esp_task_wdt_reset();
    vTaskDelay(pdMS_TO_TICKS(ms) + 1); // +1: never shorter than asked
}

static void print(void *ctx, const char *text)
{
    uart_write_bytes(CONSOLE, text, strlen(text));
}

static int read_line(void *ctx, char *buf, size_t size, uint32_t timeout_ms)
{
    static uint8_t last;
    int64_t end = esp_timer_get_time() + (int64_t)timeout_ms * 1000;
    size_t n = 0;
    uart_flush_input(CONSOLE); // a stale line must not answer a new prompt
    while (esp_timer_get_time() < end) {
        uint8_t c;
        esp_task_wdt_reset();
        if (uart_read_bytes(CONSOLE, &c, 1, pdMS_TO_TICKS(100)) != 1)
            continue;
        bool crlf = c == '\n' && last == '\r';
        last = c;
        if (crlf)
            continue;
        if (c == '\r' || c == '\n') { // an empty line counts: Enter alone stops the ramp
            buf[n] = 0;
            print(ctx, "\n");
            return (int)n;
        }
        if (c == 8 || c == 127) {
            if (n) {
                n--;
                print(ctx, "\b \b");
            }
        } else if (n + 1 < size) {
            buf[n++] = (char)c;
            uart_write_bytes(CONSOLE, &c, 1);
        }
    }
    return -1;
}

static void gate_drive(void *ctx, bool high)
{
    gpio_num_t pin = s_cfg.pin_pwm;
    gpio_set_level(pin, high); // before enabling the output, so it never glitches
    gpio_config_t io = {.pin_bit_mask = 1ULL << pin, .mode = GPIO_MODE_INPUT_OUTPUT};
    ESP_ERROR_CHECK(gpio_config(&io));
    esp_rom_gpio_connect_out_signal(pin, SIG_GPIO_OUT_IDX, false, false); // detach LEDC
}

static void gate_release(void *ctx)
{
    gpio_config_t io = {.pin_bit_mask = 1ULL << s_cfg.pin_pwm, .mode = GPIO_MODE_INPUT};
    ESP_ERROR_CHECK(gpio_config(&io));
}

static bool gate_read(void *ctx) { return gpio_get_level(s_cfg.pin_pwm); }

static bool pwm_set(void *ctx, int duty_pct)
{
    ledc_channel_config_t ch = {
        .gpio_num = s_cfg.pin_pwm,
        .speed_mode = LEDC_LOW_SPEED_MODE,
        .channel = LEDC_CHANNEL_0,
        .timer_sel = LEDC_TIMER_0,
        .duty = (uint32_t)duty_pct * (1u << DUTY_BITS) / 100,
    };
    return ledc_channel_config(&ch) == ESP_OK && gpio_input_enable(s_cfg.pin_pwm) == ESP_OK;
}

static int pwm_measure_pct(void *ctx)
{
    int high = 0;
    const int samples = 4000;
    for (int i = 0; i < samples; i++) {
        high += gpio_get_level(s_cfg.pin_pwm);
        esp_rom_delay_us(i % 3); // uneven spacing avoids locking to the PWM period
    }
    return (high * 100 + samples / 2) / samples;
}

static bool i2c_lines_high(void *ctx)
{
    gpio_config_t io = {
        .pin_bit_mask = 1ULL << s_cfg.pin_sda | 1ULL << s_cfg.pin_scl,
        .mode = GPIO_MODE_INPUT,
        .pull_up_en = GPIO_PULLUP_ENABLE,
    };
    if (gpio_config(&io) != ESP_OK)
        return false;
    delay_ms(ctx, 1);
    return gpio_get_level(s_cfg.pin_sda) && gpio_get_level(s_cfg.pin_scl);
}

static int i2c_scan(void *ctx, uint8_t *addrs, int max)
{
    i2c_master_bus_handle_t bus;
    i2c_master_bus_config_t bc = {
        .i2c_port = I2C_NUM_0,
        .sda_io_num = s_cfg.pin_sda,
        .scl_io_num = s_cfg.pin_scl,
        .clk_source = I2C_CLK_SRC_DEFAULT,
        .glitch_ignore_cnt = 7,
        .flags.enable_internal_pullup = true,
    };
    if (i2c_new_master_bus(&bc, &bus) != ESP_OK)
        return -1;
    int n = 0;
    for (int a = 0x08; a < 0x78 && n >= 0; a++) {
        esp_task_wdt_reset();
        esp_err_t e = i2c_master_probe(bus, a, 20);
        if (e == ESP_OK && n < max)
            addrs[n++] = (uint8_t)a;
        else if (e != ESP_OK && e != ESP_ERR_NOT_FOUND)
            n = -1;
    }
    i2c_del_master_bus(bus);
    return n;
}

static int pin_output(void *ctx, int g, bool level)
{
    gpio_set_level(g, level); // before enabling the output, so it never glitches
    gpio_config_t io = {.pin_bit_mask = 1ULL << g, .mode = GPIO_MODE_INPUT_OUTPUT};
    if (gpio_config(&io) != ESP_OK)
        return -1;
    esp_rom_gpio_connect_out_signal(g, SIG_GPIO_OUT_IDX, false, false); // detach I2C or LEDC
    esp_rom_delay_us(50);
    return gpio_get_level(g);
}

static int pin_input(void *ctx, int g, int pull)
{
    gpio_config_t io = {
        .pin_bit_mask = 1ULL << g,
        .mode = GPIO_MODE_INPUT,
        .pull_up_en = pull == BU_PULL_UP,
        .pull_down_en = pull == BU_PULL_DOWN,
    };
    if (gpio_config(&io) != ESP_OK)
        return -1;
    esp_rom_delay_us(100);
    return gpio_get_level(g);
}

static adc_oneshot_unit_handle_t s_adc;
static adc_cali_handle_t s_cali;

static int adc_mv(void *ctx, int g)
{
    adc_unit_t unit;
    adc_channel_t ch;
    if (adc_oneshot_io_to_channel(g, &unit, &ch) != ESP_OK || unit != ADC_UNIT_1)
        return -1; // ADC2 is shared with Wi-Fi; keep to ADC1
    if (!s_adc) {
        adc_oneshot_unit_init_cfg_t u = {.unit_id = ADC_UNIT_1};
        if (adc_oneshot_new_unit(&u, &s_adc) != ESP_OK)
            return -2;
        adc_cali_line_fitting_config_t c = {
            .unit_id = ADC_UNIT_1, .atten = ADC_ATTEN_DB_12, .bitwidth = ADC_BITWIDTH_DEFAULT, .default_vref = 1100,
        };
        if (adc_cali_create_scheme_line_fitting(&c, &s_cali) != ESP_OK)
            s_cali = NULL;
    }
    adc_oneshot_chan_cfg_t cc = {.atten = ADC_ATTEN_DB_12, .bitwidth = ADC_BITWIDTH_DEFAULT};
    if (adc_oneshot_config_channel(s_adc, ch, &cc) != ESP_OK)
        return -2;
    int sum = 0;
    for (int i = 0; i < 16; i++) {
        int raw;
        if (adc_oneshot_read(s_adc, ch, &raw) != ESP_OK)
            return -2;
        sum += raw;
    }
    int raw = sum / 16, mv;
    if (s_cali && adc_cali_raw_to_voltage(s_cali, raw, &mv) == ESP_OK)
        return mv;
    return raw * 3300 / 4095; // uncalibrated estimate
}

esp_err_t hal_esp32_init(const bu_config_t *cfg, int pwm_hz, bu_hal_t *out)
{
    s_cfg = *cfg;
    if (!bu_pin_issue(cfg, cfg->pin_pwm, true))
        gate_drive(NULL, false);

    ESP_RETURN_ON_ERROR(uart_driver_install(CONSOLE, 256, 0, 0, NULL, 0), "hal", "console");
    ledc_timer_config_t t = {
        .speed_mode = LEDC_LOW_SPEED_MODE,
        .duty_resolution = DUTY_BITS,
        .timer_num = LEDC_TIMER_0,
        .freq_hz = (uint32_t)pwm_hz,
        .clk_cfg = LEDC_AUTO_CLK,
    };
    ESP_RETURN_ON_ERROR(ledc_timer_config(&t), "hal", "PWM timer");
    *out = (bu_hal_t){
        .reset_reason = reset_reason, .delay_ms = delay_ms, .print = print, .read_line = read_line,
        .gate_drive = gate_drive, .gate_release = gate_release, .gate_read = gate_read,
        .pwm_set = pwm_set, .pwm_measure_pct = pwm_measure_pct,
        .i2c_lines_high = i2c_lines_high, .i2c_scan = i2c_scan,
        .pin_output = pin_output, .pin_input = pin_input, .adc_mv = adc_mv,
    };
    return ESP_OK;
}
