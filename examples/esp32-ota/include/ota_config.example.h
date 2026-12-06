#pragma once

// Copy to ota_config.h and fill in the device's settings before flashing.
#define RD_WIFI_SSID "YOUR_WIFI_SSID"
#define RD_WIFI_PASSWORD "YOUR_WIFI_PASSWORD"
#define RD_ORIGIN "https://updates.example.com"
#define RD_PROJECT "esp32-device"
#define RD_CLIENT_KEY "YOUR_DEVICE_CLIENT_KEY"

// Keep these in sync with the release tag: v1.0.0 -> build 1000000.
#define RD_VERSION_MAJOR 1
#define RD_VERSION_MINOR 0
#define RD_VERSION_PATCH 0

// PEM root CA that validates RD_ORIGIN's TLS certificate.
static const char RD_ROOT_CA[] = R"PEM(
-----BEGIN CERTIFICATE-----
REPLACE_WITH_YOUR_SERVER_ROOT_CA_CERTIFICATE
-----END CERTIFICATE-----
)PEM";
