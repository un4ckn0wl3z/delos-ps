# make            the payload, delos-ps.elf (needs PS5_PAYLOAD_SDK)
# make host       a Linux build that stands in for the console, for tests
# make send PS5_HOST=192.168.1.50
PS5_HOST ?= ps5
PS5_PORT ?= 9021
CA ?= third_party/cacert.pem
MBED := third_party/mbedtls-3.6.5
VER := $(shell cat ../VERSION)
SRCS := main.c homebrew.c fetch.c titles.c client.c conf.c log.c
CFLAGS := -DAPP_VERSION='"$(VER)"' -std=gnu11 -O2 -g -Wall -Wextra -Werror -I$(MBED)/include -DMBEDTLS_USER_CONFIG_FILE='"mbedtls_user_config.h"' -I.
MBED_SRC := $(wildcard $(MBED)/library/*.c)
MBED_FLAGS := -std=gnu11 -O3 -w -maes -mpclmul -msse2 -I$(MBED)/include -I$(MBED)/library -I. -DMBEDTLS_USER_CONFIG_FILE='"mbedtls_user_config.h"'
ASFLAGS_X := -DPAGE_FILE='"page.html"' -DCA_FILE='"$(CA)"'
SDK_CC := $(PS5_PAYLOAD_SDK)/bin/prospero-clang
LIBS := -lSceIpmi -lSceAppInstUtil -lSceSystemService -lSceUserService -lSceNetCtl -lkernel_sys -lpthread

all: delos-ps.elf

$(MBED) third_party/cacert.pem:
	./get-deps.sh

build/ps5/%.o: $(MBED)/library/%.c mbedtls_user_config.h
	@mkdir -p $(@D)
	$(SDK_CC) $(MBED_FLAGS) -c -o $@ $<
build/host/%.o: $(MBED)/library/%.c mbedtls_user_config.h
	@mkdir -p $(@D)
	$(CC) $(MBED_FLAGS) -c -o $@ $<

PS5_OBJ := $(patsubst $(MBED)/library/%.c,build/ps5/%.o,$(MBED_SRC))
HOST_OBJ := $(patsubst $(MBED)/library/%.c,build/host/%.o,$(MBED_SRC))

# libSceIpmi must come before libSceAppInstUtil, or the loader refuses the file.
delos-ps.elf: $(SRCS) sys_ps5.c page.S page.html app.h ../VERSION Makefile $(PS5_OBJ)
	@test -n "$(PS5_PAYLOAD_SDK)" || { echo "set PS5_PAYLOAD_SDK"; exit 1; }
	$(SDK_CC) $(CFLAGS) $(ASFLAGS_X) -o $@ $(SRCS) sys_ps5.c page.S $(PS5_OBJ) $(LIBS)

host: delos-ps-host
delos-ps-host: $(SRCS) sys_host.c page.S page.html app.h ../VERSION Makefile $(HOST_OBJ)
	$(CC) $(CFLAGS) $(HOST_FLAGS) $(ASFLAGS_X) -o $@ $(SRCS) sys_host.c page.S $(HOST_OBJ) -lpthread

send: delos-ps.elf
	nc -w 5 $(PS5_HOST) $(PS5_PORT) < delos-ps.elf

clean:
	rm -rf build delos-ps.elf delos-ps-host
.PHONY: all host send clean
