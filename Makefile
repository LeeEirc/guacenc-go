CMAKE ?= cmake
CTEST ?= ctest
TARGET ?= linux-amd64
JOBS ?= 4
# For example: CMAKE_ARGS=-DGUACENC_MACOS_SDK=/opt/sdk/MacOSX.sdk
CMAKE_ARGS ?=
.DEFAULT_GOAL := build

.PHONY: configure build native test package desktop dev clean
configure:
	$(CMAKE) --preset $(TARGET) $(CMAKE_ARGS)

build: configure
	$(CMAKE) --build --preset $(TARGET) --parallel $(JOBS)

# Rebuild the engine incrementally, then run the native window from source.
dev: build
	cd desktop && GUACENC_ENGINE="$(CURDIR)/dist/guacenc-$(TARGET)" go run .

desktop: configure
	$(CMAKE) --build --preset $(TARGET) --target desktop --parallel $(JOBS)

native: configure
	$(CMAKE) --build --preset $(TARGET) --target native --parallel $(JOBS)

test: build
	$(CTEST) --preset $(TARGET)

package: configure
	$(CMAKE) --build --preset $(TARGET) --target release --parallel $(JOBS)

clean:
	$(CMAKE) --build --preset $(TARGET) --target clean
