# ESP32 OTA with Arduino / PlatformIO

This example checks Release Dispatcher every five minutes over HTTPS and installs a higher available application build with Arduino `HTTPUpdate`. It validates the server certificate and uses the device's Client Key. The supplied environment targets an ESP32 Dev Module with an OTA-capable 4 MB partition layout.

1. Create an ESP32 project in RD with the matching chip model and enable built-in artifact verification. Generate its signing key, a Client Key for this device, and a CI upload key.
2. Copy `include/ota_config.example.h` to `include/ota_config.h`. Fill in Wi-Fi settings, the HTTPS origin without a trailing slash, project ID, device Client Key, and the root CA certificate that validates your server. The local config is ignored by Git.
3. Set `RD_VERSION_MAJOR`, `RD_VERSION_MINOR`, and `RD_VERSION_PATCH` to the version installed on the device. The first firmware uses `1.0.0` (build `1000000`).
4. Build and install the initial firmware over USB:

   ```sh
   pio run
   pio run -t upload
   pio device monitor
   ```

5. Change the patch version to `1`, rebuild, and publish `.pio/build/esp32dev/firmware.bin` to RD as `v1.0.1`. Use a web draft or the existing upload Action. The device receives build `1000001` on its next check and restarts after a successful update.

Choose the board and partition table appropriate to your hardware. Both OTA application slots must fit the image. Upload the application `.bin`; bootloaders, filesystems, partition tables, and merged flash images are separate artifacts and cannot be installed by this example. Other ESP32 chip variants require the matching board and framework support.

The example synchronizes its clock with SNTP before TLS validation. It sends the Client Key through an `Authorization: Bearer` header and leaves redirect following disabled. A 304 response means no higher build is available. HTTPUpdate checks the returned MD5; RD also exposes the file's SHA-256. These checks cover the entire downloaded file. RD's signed manifest API remains available for clients implementing Ed25519 verification; this direct OTA example authenticates releases through HTTPS.

## 中文

这是使用 Arduino `HTTPUpdate` 的 PlatformIO 示例，每五分钟检查一次更新，有更高构建时安装并重启。

1. 在 RD 创建 ESP32 项目并选择匹配的芯片型号，开启内置校验，生成项目签名密钥、设备 Client Key 和 CI 上传密钥。
2. 将 `include/ota_config.example.h` 复制为 `include/ota_config.h`，填写 Wi-Fi、HTTPS origin（末尾不加 `/`）、项目标识、设备 Client Key，以及能验证服务器证书的根 CA。配置文件已被 Git 忽略。
3. 先使用 `1.0.0`，执行上述 `pio run` 和 USB 上传命令。设备需能同步网络时间，以验证 TLS 证书。
4. 将补丁版本改为 `1`，重新编译，把 `.pio/build/esp32dev/firmware.bin` 以 `v1.0.1` 发布到 RD。设备下次检查时安装并重启。

请按实际开发板选择 `board` 和 OTA 分区表，两个应用分区都须容纳固件。上传应用 `.bin`，不要上传合并烧录镜像。其他芯片型号需选用对应开发板并确认框架支持。本示例通过 HTTPS 认证服务器；如需验证 RD 的 Ed25519 签名，使用 `latest` 清单和固定构建号下载接口。

References: [Espressif firmware image format](https://docs.espressif.com/projects/esptool/en/latest/esp32/advanced-topics/firmware-image-format.html), [Arduino HTTPUpdate](https://github.com/espressif/arduino-esp32/tree/master/libraries/HTTPUpdate).
