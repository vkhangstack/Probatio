VERSION ?= $(shell date +%Y.%m.%d)

.PHONY: check-parts desktop build-desktop dev-desktop test-desktop dev-api dev-web build test sqlc cli docker docker-kicad docker-firmware up up-kicad fw-test fw-build fw-flash bench

dev-api:       ## API + workers on :8080, SQLite in backend/data/
	cd backend && go run ./cmd/server

dev-web:       ## Vite dev server on :5173 (proxies /api to :8080)
	cd web && npm run dev

sqlc:          ## regenerate typed queries from db/queries/*.sql
	cd backend && sqlc generate

test:
	cd backend && go vet ./... && go test ./...
	cd web && npm test && npm run build

cli:           ## build the command-line checker into ./bin
	cd backend && go build -o ../bin/probatio ./cmd/probatio

docker:        ## slim multi-arch image
	docker build --target slim --build-arg VERSION=$(VERSION) -t probatio:slim -t probatio:$(VERSION) .

docker-kicad:  ## image with KiCad 10 + 3D library (amd64)
	docker build --platform linux/amd64 --target kicad --build-arg VERSION=$(VERSION) -t probatio:kicad .

docker-firmware: ## slim image + ESP32 QEMU (runs uploaded firmware)
	docker build --target firmware --build-arg VERSION=$(VERSION) -t probatio:firmware .

up:            ## run with docker compose (slim)
	docker compose up -d --build

up-kicad:      ## run with docker compose (realistic 3D)
	PROBATIO_TARGET=kicad PROBATIO_PLATFORM=linux/amd64 docker compose up -d --build

WAILS_VERSION := v3.2.0
WAILS_BIN := desktop/.tools/$(WAILS_VERSION)/wails3
# The Taskfiles call wails3 by name.
WAILS := cd desktop && PATH="$(CURDIR)/$(dir $(WAILS_BIN)):$$PATH" wails3

$(WAILS_BIN):
	GOBIN="$(CURDIR)/$(dir $@)" go install github.com/wailsapp/wails/v3/cmd/wails3@$(WAILS_VERSION)

check-parts:   ## check the part library backend/internal/analysis/parts.json
	cd backend && go test ./internal/analysis -run TestPartsFile

desktop: check-parts $(WAILS_BIN) ## desktop app with its backend binary, in desktop/bin (Probatio.app on macOS)
	$(WAILS) package

build-desktop: desktop

dev-desktop: export PROBATIO_SERVER ?= http://localhost:8080
dev-desktop: $(WAILS_BIN) ## desktop app with live reload; needs a server (make dev-api)
	$(WAILS) task dev

test-desktop:
	cd desktop && go vet ./... && go test ./...

FW := firmware/bringup
IDF_IMAGE ?= espressif/idf:v5.5.1
FW_VARIANT ?= rework

fw-test:       ## bring-up firmware logic against a simulated board (no hardware)
	mkdir -p $(FW)/build
	$(CC) -std=c11 -g -Wall -Wextra -Werror -fsanitize=undefined -fno-sanitize-recover=all -I$(FW)/components/bringup_core/include \
		$(FW)/components/bringup_core/bringup.c $(FW)/components/bringup_core/command.c $(FW)/test/test_bringup.c -o $(FW)/build/test_bringup
	$(FW)/build/test_bringup

fw-build:      ## ESP32 bring-up firmware in Docker; FW_VARIANT=asbuilt|rework
	docker run --rm -v "$(CURDIR)/$(FW):/project" -w /project $(IDF_IMAGE) idf.py -B build/$(FW_VARIANT) \
		-D SDKCONFIG=build/$(FW_VARIANT)/sdkconfig \
		-D "SDKCONFIG_DEFAULTS=sdkconfig.defaults$(if $(filter rework,$(FW_VARIANT)),;sdkconfig.rework)" build

fw-flash:      ## flash from the host: make fw-flash PORT=/dev/cu.usbserial-XXXX
	@test -n "$(PORT)" || { echo "PORT is required, e.g. PORT=/dev/cu.usbserial-0001"; exit 1; }
	cd $(FW)/build/$(FW_VARIANT) && esptool.py --chip esp32 -p $(PORT) -b 460800 write_flash @flash_args

SERVER ?= http://localhost:8080
bench: cli     ## flash + run bring-up on the real board over USB: make bench [PORT=/dev/cu.usbserial-XXXX] [REV=<revision id>]
	./bin/probatio bench -port $(or $(PORT),auto) -flash $(FW)/build/$(FW_VARIANT) $(if $(REV),-server $(SERVER) -revision $(REV))
