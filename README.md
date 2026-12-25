<p align="center"><img src="web/public/favicon.svg" width="96" alt="Probatio"></p>

# Probatio

**DRC says it's legal. Probatio says if it works.**
*Qua DRC chưa chắc đã chạy. Probatio trước khi đặt mạch.*

*Probatio, non opinio.* Proof, not opinion. *Probatio* is Latin for *test, proof, examination*.

<p align="center"><img src="docs/launch/images/01-3d-board.png" width="720" alt="Probatio report with the realistic 3D board view"></p>

ERC and DRC show that a KiCad design follows its own rules. They don't show that the board **works**. Probatio takes
the `.kicad_pcb`, the BOM and the Gerber/drill package and answers these questions:

| Question | How |
|---|---|
| Is the fab package really this PCB? | Gerber X2 / Excellon parser: layer set, outline size, via/hole counts, identical-layer detection, job-file rules vs. fab capability |
| Will the assembler build the right board? | BOM ↔ footprint cross-check: missing/extra refs, value and footprint mismatches, DNP, missing MPN |
| Can it be made? | DFM against a fab profile (JLCPCB/PCBWay/OSH Park/conservative): track, drill, annular ring (grouped per via size), aspect ratio, edge clearance, courtyard collisions, nets split into islands |
| Does each part get its voltage? | DC IR-drop solve on the real copper (tracks, vias, PTH barrels, thermal-relief spokes, zone fills), with supply and return solved separately |
| Where are the bottlenecks? | Current and A/mm² in every conductor, IPC-2221 temperature rise |
| Does the firmware match the board? | Runs your ESP32 `.bin` in QEMU, or your STM32 `.bin`/`.hex`/`.elf` in a built-in simulator, and follows each GPIO/PWM output to its header pin, net, MOSFET and load |
| How hot does it get? | Steady-state 2.5D thermal model with each part's junction temperature against its rating |

The operating point is inferred when you don't give one. Rails come from net names and the power-input connector
(e.g. `BATT_IN 8-18V` → 12 V), the path is traced through fuses and reverse-polarity FETs, and regulators are recognised
(LM2596, XL4015, AMS1117…). **Plug-in ESP32 DevKits** (two parallel 15/19/20-pin headers) are treated as one module:
a ~350 mA load on VIN/5V, plus a 3V3 rail fed by the DevKit's own LDO with a ~400 mA budget. The DevKit is also drawn in 3D.
Current is followed upstream: a 3V3 LDO loads the 5 V buck that feeds it, and the buck loads the fuse, reverse-polarity FET
or series diode and the connector in front of it. A switching regulator feeds its rail through its inductor.
Every inference is shown to the user so they can replace it with real values.

A buck converter's output is traced through its inductor, so the net name does not matter, and its voltage comes from the
feedback resistors when the part's reference voltage is in the library.

**"Pass" means simulated, not just "nothing found".** The verdict is at most *review* while a regulator could not be traced, an
output voltage is unknown, or a connector takes power from a rail and nobody has entered its current. Enter each
connector's highest continuous current in the scenario, or 0 if it draws nothing.

A module that plugs into female headers (its footprint says so, or uses pin-socket 3D models) is not treated as soldered:
its heat reaches the board only through the pins and the air gap. The contact resistance is a guess, so measure the
module's temperature on the real board.

Part figures (diode drop, on-resistance, converter efficiency, ratings) come from the manufacturer's datasheet for parts
listed in `backend/internal/analysis/parts.json`, when both the value and the footprint match. The run's power tab lists
every figure used with its source: datasheet, similar part, KiCad library, assumed or entered by you.

If KiCad is installed on the machine that runs the analysis, its symbol libraries are a second source, read once at the
first simulation. They hold no tables, only a one-line description and a datasheet link, so Probatio takes the rated
current of regulators and rectifiers from them, and links the datasheet of parts whose figures are assumed. `parts.json`
always comes first. Set `KICAD_SYMBOL_DIR` if the libraries are in an unusual place.

To add or change a part, edit `parts.json` and rebuild (`make desktop`, or restart/rebuild the server). The file is built
into the program. `make check-parts` checks it, and `make desktop` runs that first. Fields, in V, A, Ω and °C:

| Field | Meaning |
|---|---|
| `part`, `maker`, `url` | name shown in the report and the datasheet link (required) |
| `match` | regular expression for one whole word of the part's value on the PCB (required) |
| `package` | regular expression found in the footprint name; leave out for any |
| `vf` | diode: maximum forward voltage `v` at current `a` |
| `ron` | MOSFET: maximum on-resistance `ohm` at gate drive `vgs`; for a fuse one entry with `vgs` 0 |
| `efficiency` | converter: `ratedA`, and per input voltage `vin` ten values `pct` for 10…100 % load |
| `vref` | converter: typical feedback voltage, used with the feedback resistors to find the output voltage |
| `maxA`, `maxTjC`, `thetaJB`, `loadA` | rated current, junction limit, °C/W to the board, supply current |
| `similar` | `true` if the PCB names only a type (a fuse rating), not a manufacturer's part |
| `note` | test conditions and datasheet revision |

## Altium Designer, EasyEDA and fab-only checks

| Input | Slim image | KiCad image |
|---|---|---|
| KiCad `.kicad_pcb` | ✅ full analysis | ✅ full analysis + real 3D |
| Altium `.PcbDoc`, EasyEDA Std `.json`/zip, EasyEDA Pro `.epro`, Eagle `.brd` | ❌ 501 with a clear message | ✅ converted with `kicad-cli pcb import`, then full analysis |
| Gerber/drill zip and/or BOM, **no PCB** | ✅ fab-only check | ✅ fab-only check |

- **Import**: the original file is kept (`source`) next to the converted `.kicad_pcb`. Importer warnings become findings,
  and the report shows which tool the board came from. kicad-cli exits 0 even when an import fails, so Probatio treats
  "no valid board written" as the failure signal and shows the importer's own error message.
- **BOM**: reads Altium CSV (value in `Comment`, `Manufacturer Part Number 1`) and EasyEDA exports
  (UTF-16, tab-separated, `Name` / `Manufacturer Part` / `Supplier Part`).
- **Gerber/drill**: reads Altium names (`.GTL/.GBL/.GKO/.GM1`, `.TXT` NC drill with `;FILE_FORMAT=` and `;TYPE=PLATED`,
  `RoundHoles`/`SlotHoles`, `.GD1/.GG1` drill drawings ignored) and EasyEDA names (`Gerber_*.G*`, `Drill_PTH_Through.DRL`,
  `METRIC,LZ,000.000`). Side files (`.DRR`, `.EXTREP`, `How-to-order-PCB.txt`…) are skipped.
- **Fab-only**: checks layer set, duplicate layers, outline, drill and track limits, job-file rules, plated vs.
  non-plated holes, and the BOM on its own. There is no power or thermal simulation without the PCB.

The import path has been tested against the real kicad-cli 10.0.5 and 10.0.9 with corrupt files only, which gives a
clean error. A conversion of a real Altium/EasyEDA board has not been verified yet because no sample file was available.

## Run in production (Docker)

```bash
docker compose up -d                                     # slim image, http://localhost:8080
PROBATIO_TARGET=kicad docker compose up -d --build       # + KiCad 10: realistic 3D boards
```

| Image | Size | Arch | 3D view |
|---|---|---|---|
| `slim` (default) | ~30 MB, distroless, no shell | amd64 + arm64 | simplified procedural board |
| `firmware` | ~310 MB, `slim` + ESP32 QEMU | amd64 + arm64 | simplified procedural board |
| `kicad` | ~1.5 GB, built on `kicad/kicad:10.0-full`, + ESP32 QEMU | amd64 (works on Apple Silicon through emulation) | real KiCad STEP models via `kicad-cli pcb export glb` |

Production defaults: the container runs as a non-root user with a read-only root filesystem, `no-new-privileges`, all
capabilities dropped, a 2 GB memory limit, a `HEALTHCHECK`, JSON logs with rotation and graceful shutdown. All state is
in `./probatio-data`, which holds one SQLite database.

Compose uses the `slim` image unless `PROBATIO_TARGET` is set. To keep another one, put it in `.env` next to
`docker-compose.yml`. All images share the same data directory, so you can switch at any time:
```bash
printf 'PROBATIO_TARGET=kicad\nPROBATIO_PLATFORM=linux/amd64\n' > .env
```

| Env | Default | |
|---|---|---|
| `ADDR` | `:8080` | listen address |
| `DB_PATH` | `/data/probatio.db` | SQLite database (WAL mode) |
| `WORKERS` | `2` | parallel simulations |
| `LOG_FORMAT` | `json` in Docker | `text` or `json` |
| `QEMU_XTENSA` | auto-detected | Espressif QEMU that runs uploaded firmware |
| `KICAD_CLI`, `KICAD_3DMODEL_DIR` | auto-detected | realistic 3D |
| `KICAD_SYMBOL_DIR` | auto-detected | rated currents and datasheet links from KiCad's symbols |

Backup while running (consistent snapshot through `VACUUM INTO`):
```bash
docker compose exec probatio /app/probatio-server backup /data/backup-$(date +%F).db
docker compose cp probatio:/data/backup-$(date +%F).db .
```
Put a reverse proxy (Caddy, nginx, Traefik) in front of it for TLS and authentication. Probatio has no user accounts.

## Develop

```bash
make dev-api      # Go API + workers on :8080, SQLite in backend/data/
make dev-web      # Vite on :5173, proxies /api
make test         # go vet + go test (incl. HTTP + SQLite integration) + web build
make sqlc         # regenerate typed queries after editing db/queries/*.sql
```

## Desktop app (Wails)

`desktop/` is a native app (Go, [Wails v3](https://v3.wails.io)) with the same UI as the browser. The build also compiles
the backend and ships it inside the app as `probatio-server`, so it needs no Docker and no separate server.

```bash
make desktop         # app + backend: desktop/bin/Probatio.app on macOS, packages on Linux and Windows
make dev-desktop     # live reload; run make dev-api in another terminal
```

- **Server**: the app starts its own server on a free port of 127.0.0.1 and stops it when it quits. The database and
  `server.log` are in `~/Library/Application Support/Probatio` (macOS), `~/.config/Probatio` (Linux) or
  `%AppData%\Probatio` (Windows). KiCad and QEMU are used if they are installed on the computer.
- **Another server**: click the server name in the header to use, for example, a shared one. `PROBATIO_SERVER=http://host:8080`
  does it for one start.
- **Real board over USB**: works without Chrome on macOS and Linux. Pick the port on the run's **Real board** tab. Closing
  or reloading the app turns the motor off and resets the ESP32. On Windows use Chrome/Edge or the CLI.
- **Files**: uploaded files of a revision are saved through the system's save dialog.
- The macOS app is signed ad hoc and built for the Mac's own CPU. To give it to others, sign it with a Developer ID.
- Build Linux packages (deb, rpm, Arch; GTK 4 and WebKitGTK 6.0) on Linux. The Windows installer needs NSIS;
  without it, `cd desktop && .tools/v3.2.0/wails3 build GOOS=windows GOARCH=amd64` makes the two `.exe` files. Keep them in one folder.

## CLI (CI pipelines)

```bash
docker run --rm -v "$PWD:/w" -w /w --entrypoint /app/probatio probatio:slim \
  -pcb board.kicad_pcb -bom fab/bom.csv -gerber gerbers.zip -scenario scenario.json
# exit code: 0 pass · 1 review · 2 fail · 3 input error
```

## Firmware check

Upload the firmware together with the PCB (or use `probatio -firmware app.bin`).

**ESP32**: the `.bin` from the build. Both the application image and a full
image from `esptool merge_bin` work. Probatio checks the file, runs it in Espressif's QEMU (10 s once the application starts, longer on slow hosts), and compares what it
does with the copper. It finds:

- nets that control a transistor but sit on an input-only pin (GPIO34–39), and nets on flash or USB-serial pins
- outputs the firmware drives on header pins that are not connected, such as a build for another pin map
- transistors the firmware never turns on, or turns on with no load current in the scenario
- crashes and unexpected resets, with the serial log in the **Firmware** tab
- firmware built for another chip than the one on the board

```bash
make docker-firmware                                       # slim image + QEMU, ~310 MB, amd64 + arm64
PROBATIO_TARGET=firmware docker compose up -d --build
```

The `kicad` image also includes QEMU. In the `slim` image, which has none, ESP32 files and the pin map are still checked, but the firmware is not run. STM32 firmware runs in every image.

**STM32**: `.bin`, `.hex` or `.elf`, for F0, F1, F3, F4, F7, G0, G4 and L4 parts. Probatio reads the part number from the
footprint (`STM32F103C8T6`, or a Blue Pill, Black Pill or Nucleo) and runs the firmware for 10 simulated seconds as that part, in
its own interpreter: no QEMU needed. Pins are matched by the pin names KiCad stores on the pads, or by ST's pinout for the full
part number. GPIO, timer PWM, SysTick, interrupts, DMA and UART output are modelled. Inputs follow their pull resistors, ADCs
read 0, no I2C/SPI/UART device answers, and USB, CAN and watchdogs do not work. Peak duty counts what the firmware sets
without those inputs. H7, H5, U5, F2, L0, L1, C0 and WB are recognised but not run.

ESP32 limits: not S2/S3/C3. The pin map is known for 30-pin (DOIT V1) and 38-pin (DevKitC) boards and for
ESP32-WROOM-32 modules. Other boards with the same pin count may use another order. In the simulator inputs read 0, no
I2C/SPI device answers, and Wi-Fi, Bluetooth and watchdogs do not run. An application image gets a standard bootloader and
partition table, so upload the merged image if the firmware needs its own partitions. Switching loss is not modelled.

Heat follows the firmware: a load behind a low-side transistor that the firmware drives by PWM heats the board at the highest
duty seen in the simulation. Voltage drop and current limits keep the full load current. The full current is also used for
heat when the firmware crashes, resets or never drives the pin. Transistors are assumed to have 50 mΩ on-resistance unless you
enter their power in the scenario.

## Board bring-up firmware

`firmware/bringup` is ESP32 firmware (ESP-IDF, C) that tests the real board step by step: boot, pins, rails, gate drive,
PWM, I2C, then a guarded motor ramp. It targets the demo board. See [firmware/bringup/README.md](firmware/bringup/README.md).

## Real board over USB

**In the browser (Chrome/Edge, on `http://localhost` or HTTPS):** open a run, tab **Real board**, *Connect board* and pick the
USB port. *Run bring-up* shows the console and the steps live and saves the result; *Pin control* reads and drives each
GPIO by its net (from the board's pin map), reads ADC1 pins, scans I2C and drives the motor gate after ARM. **STOP**
sends Enter and `OFF`, then resets the ESP32. The browser opens the port itself, so this works with Probatio in Docker.
Flash `firmware/bringup` first (`make fw-flash`).

**From a terminal:**

`probatio bench` runs `firmware/bringup` on the board you built and stores the result next to the simulation. It runs on
the computer the DevKit is plugged into, not in Docker: Docker on macOS cannot reach USB devices.

```bash
make cli
./bin/probatio bench -list                                   # /dev/cu.usbserial-0001, /dev/cu.wchusbserial…, /dev/ttyUSB0…
./bin/probatio bench -flash firmware/bringup/build/rework \
    -server http://localhost:8080 -revision 12                # or: make bench REV=12
```

It opens the port (115200 8N1, exclusive), resets the ESP32 through DTR/RTS, mirrors the console and sends what you type,
so you answer the multimeter and ammeter prompts in the same terminal. When the firmware prints `BRINGUP verdict=…` the
result goes to the revision's **Real board** tab (`POST /api/revisions/{id}/bench`) and, with `-out result.json`, to a file.
Ctrl-C or Ctrl-] sends Enter, which ends the motor ramp, then resets the ESP32 so R2 turns Q1 off. Answers piped on stdin
are sent one per prompt, because the firmware flushes its input each time it asks.

Exit code: 0 pass · 1 incomplete · 2 fail · 3 stopped, unplugged or error. If no port shows up, the cable is charge-only or
the CP210x/CH340 driver is missing.

## Exporting from KiCad

There is a full step-by-step guide in the app under **Guide** (English / Tiếng Việt). In short:

1. In the PCB editor run **Fill All Zones** (`B`) and **DRC**, then save.
2. **Gerbers**: File → Fabrication Outputs → Gerbers. Turn on X2 format, netlist attributes and the job file. Leave *Plot on All Layers* empty.
3. **Drill**: Generate Drill Files. Use Excellon, mm, PTH/NPTH in separate files, absolute origin. Zip the `fab/` folder.
4. **BOM**: Schematic → Tools → Generate Bill of Materials → CSV with Reference, Value, Footprint, Qty (plus MPN/LCSC/DNP).

The same steps from the command line (tested with KiCad 10.0.5):
```bash
kicad-cli pcb export gerbers --output fab/ --layers F.Cu,B.Cu,F.Paste,B.Paste,F.SilkS,B.SilkS,F.Mask,B.Mask,Edge.Cuts board.kicad_pcb
kicad-cli pcb export drill --output fab/ --format excellon --excellon-separate-th --generate-map board.kicad_pcb
kicad-cli sch export bom --output fab/bom.csv --fields 'Reference,Value,Footprint,${QUANTITY},MPN,LCSC,${DNP}' \
  --labels 'Reference,Value,Footprint,Qty,MPN,LCSC,DNP' --group-by Value,Footprint board.kicad_sch
(cd fab && zip ../gerbers.zip *.g* *.drl *.gbrjob)
```

## Operating scenario

Describe how the board is really used (see `examples/esp-drone.scenario.json`):
```jsonc
{
  "ambientC": 35, "airflowMs": 0, "fabProfile": "jlcpcb-standard",
  "rails":      [{ "net": "+BATT", "voltage": 12, "source": ["J1"], "maxDropPct": 3, "maxCurrentA": 5 }],
  "regulators": [{ "ref": "U1", "inNet": "+BATT", "outNet": "+5V", "returnNet": "GND", "type": "switching", "efficiency": 0.85 }],
  "loads":      [{ "ref": "J9", "net": "/VSERVO", "returnNet": "GND", "currentA": 1.2 },
                 { "ref": "Q1", "returnNet": "GND", "currentA": 1.5 }],   // return-only sink (low-side FET)
  "parts":      [{ "ref": "U1", "thetaJB": 10, "maxTempC": 125 }]
}
```

## Languages
The UI is in **English and Vietnamese**. Findings, notes and assumptions are sent as message codes with arguments
(`backend/internal/analysis/messages.go`), and the UI translates them (`web/src/locales/`). Every new message code
needs an entry in `web/src/locales/messages.ts`.

## Stack and layout
Go 1.27 · `net/http` · **SQLite** (pure-Go `modernc.org/sqlite`, no CGO) with **sqlc** · React 19 · TypeScript ·
Tailwind CSS v4 · TanStack Query · three.js / react-three-fiber.

```
backend/
  cmd/server        API + workers + healthcheck/backup     cmd/probatio   CLI
  internal/kicad    s-expression + board model (KiCad 5–10)
  internal/gerber   RS-274X, Excellon, .gbrjob, zip
  internal/bom      CSV (KiCad/JLC/generic), ref ranges, value parsing
  internal/sim      sparse conductance system + PCG solver
  internal/analysis checks, DC network, thermal grid, module detection, messages
  internal/fwsim    firmware image checks, ESP32 QEMU run, GPIO/PWM tracking
  internal/stm32sim Cortex-M interpreter, STM32 peripherals and pinouts
  internal/model3d  kicad-cli GLB export + cache
  internal/store    sqlc output (do not edit)        db/migrations, db/queries
web/src             pages/ (incl. GuidePage), components/Board3D, BoardView, ScenarioEditor, locales/
```

## Accuracy and limits
- The DC results match a hand calculation (ρL/wt) within 5 % in the tests. The thermal model's energy balance closes within 3 %. Absolute temperatures are first-order estimates (±20–30 %).
- Copper resistance follows the local board temperature: the DC and thermal solves repeat until the hotspot settles.
- Load currents that you don't enter are typical values per part type, and they usually matter more than the solver. Enter measured currents for results you can rely on.
- DC only: no AC impedance, decoupling or signal-integrity analysis, and no transients (motor inrush).
- Zone fills are read from the saved file, so refill them before exporting.
