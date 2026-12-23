idf_component_register(SRCS "app_main.c" "hal_esp32.c" INCLUDE_DIRS "."
    PRIV_REQUIRES bringup_core esp_driver_gpio esp_driver_ledc esp_driver_i2c
                  esp_driver_uart esp_adc esp_timer esp_system esp_rom)
