BINARY_NAME := nox
BUILD_DIR := bin
CMD_DIR := ./cmd/noxd

ifeq ($(OS),Windows_NT)
  BINARY := $(BUILD_DIR)/$(BINARY_NAME).exe
else
  BINARY := $(BUILD_DIR)/$(BINARY_NAME)
endif

.PHONY: build run clean

build:
	go build -o $(BINARY) $(CMD_DIR)

run: build
	$(BINARY) tui

clean:
	rm -rf $(BUILD_DIR)
