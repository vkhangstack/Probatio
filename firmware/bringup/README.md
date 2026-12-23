# Board bring-up firmware

Probatio checks the design. This firmware checks the board you built, one step at a time, and only drives the motor once
everything before it has passed. Target: `examples/demo-board` with a 30-pin ESP32 DevKit (DOIT V1 pinout), ESP-IDF 5.5.

## The demo board needs two wire fixes

The pin map comes from the nets on J2 and J3 in `probatio-demo.kicad_pcb`:

| Net | Header pin | DevKit pin | As built | After rework |
|---|---|---|---|---|
| `/PWM` | J2 pin 5 | GPIO35 | **Input-only, cannot drive Q1** | GPIO25 (J2 pin 8) |
| `/SCL` | J3 pin 3 | GPIO1 (TX0) | **Shared with the USB serial console** | GPIO21 (J3 pin 5) |
| `/SDA` | J3 pin 2 | GPIO22 | OK | unchanged |

Other DevKits use a different pin order, so compare the labels on yours first. Rework, with power off:

1. Wire the `/PWM` side of R1 to J2 pin 8. The old trace can stay, because GPIO35 is only an input.
2. **Cut** the `/SCL` trace at J3 pin 3, then wire J5 pin 4 to J3 pin 5.

## Steps

| Step | Passes when | Needs |
|---|---|---|
| `boot` | The last reset was not a brownout, watchdog or crash | |
| `pins` | The PWM GPIO can drive an output and is not a flash, console, boot-glitch or I2C pin | |
| `rails` | Your multimeter readings are in range: 12 V ±10 %, 5 V ±5 %, 3.3 V ±5 % | |
| `gate` | The PWM net goes high and low, and R2 discharges the gate when released (motor **disconnected**) | `pins`, `rails` |
| `pwm` | 10/50/90 % duty measures within ±5 points at the pin | `gate` |
| `i2c` | The bus idles high and at least one device answers. No device is a `SKIP` | `rails` |
| `ramp` | Duty rises to 50 % in 10 % steps with every ammeter reading at or below 1000 mA | `boot`, `pwm` |

Each step prints one line for scripts, followed by a verdict of `PASS`, `FAIL` or `INCOMPLETE` (something was skipped):

```
BRINGUP step=pins result=FAIL code=input_only detail="PWM on GPIO35 cannot drive the motor gate"
BRINGUP verdict=FAIL
```

## Command mode (single pins)

After the reset the firmware waits 3 s: `CMD` enters command mode, Enter or nothing starts the bring-up sequence.
The bring-up also ends in command mode. Probatio's **Real board → Pin control** sends these over Web Serial; any
terminal works too. One reply line per command, starting with `OK` or `ERR <code>`:

| Command | Does |
|---|---|
| `GPIO <n> IN [NONE\|UP\|DOWN]` | Reads a pin. GPIO34-39 have no pulls. |
| `GPIO <n> OUT 0\|1` | Drives a pin and reads it back (`read=`). A mismatch means a short or a heavy load. |
| `ADC <n>` | mV on an ADC1 pin (GPIO32-39), calibrated where eFuse data exists. |
| `I2C SCAN` | Idle level, then the addresses that answer. |
| `ARM`, `PWM <%>`, `OFF` | Motor gate only: `PWM` above 0 or `GPIO <pwm> OUT 1` needs `ARM`, and is capped at `max_duty`. |
| `PING`, `INFO`, `HELP` | Keep-alive and status. |

Flash pins (6-11) and the console (1, 3) are refused. While armed, the motor turns off when no command arrives for
3 s (`EVENT off reason=idle`), so a closed tab or a pulled cable stops it; the web UI sends `PING` every second.

## Motor safety

- The ramp starts only after you type `ARM`. It stops on Enter, on any input that is not a number, on a reading over the
  limit, or after 30 s without a reading.
- A hung task trips the 5 s watchdog. The chip resets, the pin floats and R2 turns Q1 off.
- **The board has no current sensor.** The limit is only as good as your ammeter reading, and it cannot react to a stall
  or a short. Use a current-limited supply and keep a hand on its switch.
- The 1 A limit protects the demo board's deliberate 0.3 mm `/MOT_N` trace (about 10 °C rise by IPC-2221, 1 oz copper).
  Do not raise it for the 3 A motor without widening that trace.

## Try it in Probatio

`build/<variant>/probatio_bringup.bin` is also a sample for Probatio's firmware upload. The simulator cannot answer the
prompts, so the run ends at the `rails` step, after the pin check. `asbuilt` shows the GPIO35 problem, and `rework` shows
GPIO25 driven on a pin the original PCB leaves unconnected.

## Use

Before plugging in the DevKit, power the board from 12 V and check that J2 pin 15 is 5 V.

```bash
make fw-test                                      # sequence logic against a simulated board
make fw-build                                     # reworked board, built in Docker
make fw-build FW_VARIANT=asbuilt                  # original board: reports the pin faults, never drives the motor
make fw-flash PORT=/dev/cu.usbserial-0001         # needs esptool.py on the host
screen /dev/cu.usbserial-0001 115200              # then press EN on the DevKit
```

Pins, duty and current limits are in `main/Kconfig.projbuild`. For another board, change those and the rail table in
`components/bringup_core/bringup.c`. That component has no ESP-IDF dependency; the hardware code is in `main/hal_esp32.c`.
