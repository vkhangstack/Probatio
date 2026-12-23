#pragma once
#include "bringup.h"
#include "esp_err.h"

// Forces the motor gate low (when the pin can) and installs the console driver.
esp_err_t hal_esp32_init(const bu_config_t *cfg, int pwm_hz, bu_hal_t *out);
