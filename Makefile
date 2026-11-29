# Swagger Hub — developer tasks. On Windows without make, see README.md for PowerShell equivalents.

TAILWIND_VERSION ?= v3.4.19

ifeq ($(OS),Windows_NT)
  EXE           := .exe
  TAILWIND_ASSET := tailwindcss-windows-x64.exe
else
  EXE           :=
  UNAME_S := $(shell uname -s)
  UNAME_M := $(shell uname -m)
  ifeq ($(UNAME_S),Darwin)
    TAILWIND_ASSET := tailwindcss-macos-$(if $(filter arm64,$(UNAME_M)),arm64,x64)
  else
    TAILWIND_ASSET := tailwindcss-linux-$(if $(filter aarch64 arm64,$(UNAME_M)),arm64,x64)
  endif
endif

TAILWIND := bin/tailwindcss$(EXE)
CSS_IN   := web/tailwind/input.css
CSS_OUT  := web/static/css/app.css
TW_CFG   := web/tailwind/tailwind.config.js

.PHONY: run build test vet check tailwind css css-watch

run: ## Start the server (reads .env)
	go run ./cmd/server

build: ## Build the server binary into bin/
	go build -o bin/swagger-hub$(EXE) ./cmd/server

test: ## Run all tests (DB tests need TEST_DATABASE_URL)
	go test ./...

vet:
	go vet ./...

check: vet test ## Build, vet and test
	go build ./...

tailwind: $(TAILWIND) ## Download the Tailwind standalone CLI into bin/

$(TAILWIND):
	mkdir -p bin
	curl -sSL -o $(TAILWIND) https://github.com/tailwindlabs/tailwindcss/releases/download/$(TAILWIND_VERSION)/$(TAILWIND_ASSET)
	chmod +x $(TAILWIND)

css: $(TAILWIND) ## Build minified CSS
	$(TAILWIND) -c $(TW_CFG) -i $(CSS_IN) -o $(CSS_OUT) --minify

css-watch: $(TAILWIND) ## Rebuild CSS on template/JS changes
	$(TAILWIND) -c $(TW_CFG) -i $(CSS_IN) -o $(CSS_OUT) --watch
