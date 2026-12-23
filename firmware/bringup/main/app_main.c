#include <strings.h>

#include "bringup.h"
#include "esp_err.h"
#include "esp_task_wdt.h"
#include "hal_esp32.h"
#include "sdkconfig.h"
#include "soc/uart_pins.h"

void app_main(void)
{
    const bu_config_t cfg = {
        .pin_pwm = CONFIG_BRINGUP_PIN_PWM,
        .pin_sda = CONFIG_BRINGUP_PIN_SDA,
        .pin_scl = CONFIG_BRINGUP_PIN_SCL,
        .pin_console_tx = U0TXD_GPIO_NUM,
        .pin_console_rx = U0RXD_GPIO_NUM,
        .max_duty_pct = CONFIG_BRINGUP_MAX_DUTY_PCT,
        .duty_step_pct = CONFIG_BRINGUP_DUTY_STEP_PCT,
        .max_current_ma = CONFIG_BRINGUP_MAX_CURRENT_MA,
        .reply_timeout_ms = CONFIG_BRINGUP_REPLY_TIMEOUT_S * 1000u,
    };
    bu_hal_t hal;
    static bu_result_t results[BU_STEP_COUNT];

    ESP_ERROR_CHECK(hal_esp32_init(&cfg, CONFIG_BRINGUP_PWM_HZ, &hal));
    ESP_ERROR_CHECK(esp_task_wdt_add(NULL));
    hal.print(hal.ctx, "\nProbatio board bring-up\n");
    // A host that wants to drive single pins (Probatio's web UI) answers CMD; anything else, or nothing, runs
    // the bring-up sequence.
    char mode[8];
    hal.print(hal.ctx, "Type CMD within 3 s for command mode, Enter to start bring-up> ");
    int n = hal.read_line(hal.ctx, mode, sizeof mode, 3000);
    if (!(n == 3 && strcasecmp(mode, "CMD") == 0)) {
        if (n < 0)
            hal.print(hal.ctx, "\n");
        bu_run(&cfg, &hal, results);
        hal.print(hal.ctx, "Motor is off. Press RESET (EN) to run again.\n");
    }
    bu_cmd_loop(&cfg, &hal); // never returns; read_line keeps feeding the watchdog
}
