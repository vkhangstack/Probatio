Real programs, compiled with arm-none-eabi-gcc 12.2, that `sim_test.go` runs. Sources are in `src/`.

| File | Program | Built with |
|---|---|---|
| `hal_f103.bin.gz` | `main.c` + `board_f1.h`: clocks, PWM, timer interrupt, UART, DMA, I2C, ADC | ST HAL and CMSIS (BSD-3-Clause, Apache-2.0) |
| `hal_g071.hex.gz` | `main.c` + `board_g0.h`, Cortex-M0+ | same |
| `reg_f767.bin.gz` | `reg.c`: registers only, double-precision FPU | CMSIS (Apache-2.0) |
| `freertos_f411.bin.gz` | `rtos.c`: two tasks, a queue, FPU context switches | FreeRTOS-Kernel (MIT) |

`cm4.*` and `cm7.*` compare the CPU with QEMU: 1,800 random instructions each (`.idx` lists them) and the registers QEMU's
`mps2-an386` (Cortex-M4) and `mps2-an500` (Cortex-M7) held after each one (`.ram`, from 0x20001000). To make a new set:

```bash
# image: debian:12-slim + gcc-arm-none-eabi qemu-system-arm python3
docker run --rm -v "$PWD/src:/src:ro" -v "$OUT:/w" IMAGE bash /src/run_cpu.sh 5 cortex-m4 fpv4-sp-d16 cm4 mps2-an386
```
