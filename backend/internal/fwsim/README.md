`bootloader_esp32.bin` is the unmodified second-stage bootloader that ESP-IDF v5.5.1 builds (Apache-2.0, 4 MB flash).
It is used only to boot uploads that contain just the application. To refresh it: `make fw-build`, then copy
`firmware/bringup/build/rework/bootloader/bootloader.bin` here.

`testdata/motor_demo.trace` holds the GPIO and LEDC register writes QEMU logged for a small ESP-IDF 5.5.1 program:
20 kHz PWM on GPIO25 from 10 to 60 %, GPIO4 high, and I2C on GPIO22 (SDA) / GPIO21 (SCL).
