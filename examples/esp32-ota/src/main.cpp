#include <Arduino.h>
#include <HTTPClient.h>
#include <HTTPUpdate.h>
#include <WiFi.h>
#include <WiFiClientSecure.h>
#include <time.h>

#if __has_include("ota_config.h")
#include "ota_config.h"
#else
#include "ota_config.example.h"
#endif

static_assert(RD_VERSION_MAJOR >= 0 && RD_VERSION_MAJOR <= 999, "Invalid major version");
static_assert(RD_VERSION_MINOR >= 0 && RD_VERSION_MINOR <= 999, "Invalid minor version");
static_assert(RD_VERSION_PATCH >= 0 && RD_VERSION_PATCH <= 999, "Invalid patch version");
static constexpr uint32_t currentBuild =
    RD_VERSION_MAJOR * 1000000UL + RD_VERSION_MINOR * 1000UL + RD_VERSION_PATCH;
static constexpr uint32_t checkInterval = 5 * 60 * 1000UL;

static void checkForUpdate() {
  if (WiFi.status() != WL_CONNECTED) {
    return;
  }
  if (time(nullptr) < 1700000000) {
    Serial.println("Waiting for clock sync before checking TLS certificates.");
    return;
  }

  WiFiClientSecure transport;
  transport.setCACert(RD_ROOT_CA);
  HTTPClient request;
  const String url = String(RD_ORIGIN) + "/api/v1/projects/" + RD_PROJECT +
                     "/ota?current_build=" + String(currentBuild);
  if (!request.begin(transport, url)) {
    Serial.println("Could not initialize the OTA request.");
    return;
  }
  request.addHeader("Authorization", String("Bearer ") + RD_CLIENT_KEY);
  httpUpdate.rebootOnUpdate(false);
  const auto result = httpUpdate.update(request, String(currentBuild));
  request.end();

  switch (result) {
    case HTTP_UPDATE_OK:
      Serial.println("Firmware installed. Restarting.");
      ESP.restart();
      break;
    case HTTP_UPDATE_NO_UPDATES:
      Serial.println("No higher build available.");
      break;
    case HTTP_UPDATE_FAILED:
      Serial.printf("OTA failed (%d): %s\n", httpUpdate.getLastError(),
                    httpUpdate.getLastErrorString().c_str());
      break;
  }
}

void setup() {
  Serial.begin(115200);
  WiFi.mode(WIFI_STA);
  WiFi.begin(RD_WIFI_SSID, RD_WIFI_PASSWORD);
  // TLS certificate validation needs an accurate clock. SNTP keeps retrying.
  configTime(0, 0, "pool.ntp.org", "time.cloudflare.com");
}

void loop() {
  static uint32_t lastCheck = 0;
  static bool firstCheck = true;
  if (WiFi.status() == WL_CONNECTED && time(nullptr) >= 1700000000 &&
      (firstCheck || static_cast<uint32_t>(millis() - lastCheck) >= checkInterval)) {
    firstCheck = false;
    lastCheck = millis();
    checkForUpdate();
  }
  delay(100);
}
