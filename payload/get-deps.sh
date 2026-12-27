#!/usr/bin/env bash
# mbedTLS (Apache-2.0) and Mozilla's root certificates, both checked by hash.
set -euo pipefail
cd "$(dirname "$0")"; mkdir -p third_party; cd third_party
V=3.6.5
if [ ! -d mbedtls-$V ]; then
  curl -fsSL -o m.tar.bz2 "https://github.com/Mbed-TLS/mbedtls/releases/download/mbedtls-$V/mbedtls-$V.tar.bz2"
  echo "4a11f1777bb95bf4ad96721cac945a26e04bf19f57d905f241fe77ebeddf46d8  m.tar.bz2" | sha256sum -c -
  tar xjf m.tar.bz2 && rm m.tar.bz2
fi
if [ ! -f cacert.pem ]; then
  curl -fsSL -o c.whl "https://files.pythonhosted.org/packages/6d/39/5eec3296860b94ac20bb8ed807725b88f6adfab3f343df592afd975f5f86/certifi-2026.11.20-py3-none-any.whl"
  echo "7422df25243767b9877031a2248cb14d09ddac9beee846f4cef3d5c9191d488f  c.whl" | sha256sum -c -
  unzip -p c.whl certifi/cacert.pem > cacert.pem && rm c.whl
fi
