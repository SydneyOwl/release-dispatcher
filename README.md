# Release Dispatcher

English · [简体中文](README_CN.md)

Release Dispatcher is a self-hosted service for software releases and updates. Publish artifacts through the web console or your CI platform, deliver signed update manifests to devices, and share specific releases by link. It supports Android, Kindle Voyage, ESP32 OTA, Windows, Linux, and macOS. The service runs in a single container, with the database and artifacts stored in `/data`. Each project has its own credentials and signing key.

- [Deployment and first-time setup](#deployment)
- [Create a project and manage releases](#create-a-project)
- [GitHub Actions](#github-actions)
- [Device backups and restore](#device-backups-and-restore)
- [Device setup](#device-setup) and [API](#api)
- [License](#license)

## Screenshots

The screenshots use demo data.

![Project overview showing the current releases and signing status for Android and Kindle projects](docs/screenshots/project-overview-en.jpg)

<details>
<summary>Release history and GitHub Actions runs</summary>

![Release history showing artifact verification results, release sources, and linked GitHub Actions runs](docs/screenshots/release-history-en.jpg)

</details>

<details>
<summary>Project settings and GitHub Actions connection</summary>

![Project settings showing verification, device setup, workflow connection, and upload configuration](docs/screenshots/project-settings-en.jpg)

</details>

## Deployment

Run the following command from the repository root, then open `http://localhost:8088` in your browser.

```sh
docker compose up -d
```

To pin the image to a specific version, set the `image:` tag in `compose.yml`.

By default, the service port binds to the deployment host's loopback address. On first startup, the service generates a master key in the persistent volume at `/data/master-key` with permissions `0600`. New containers reuse that key. When creating a backup, keep the database, artifacts, and master key together. Take a consistent snapshot that supports SQLite or pause writes before backing up the entire volume. If an existing database is missing its master key, restore the key from backup before starting the service.

### Create the first administrator

On first startup, the container prints an `Administrator setup code` in its logs. Check the logs from the Compose directory on the deployment host. Enter the latest code on the **Create administrator** page, then set your username and password.

```sh
docker compose logs dispatcher
```

The setup code expires after 10 minutes. If it expires, run `docker compose restart dispatcher` to print a new code and invalidate the previous one. Creating the administrator takes you straight to the console. Once the account exists, later startups skip setup code generation.

Public deployments protect administrator sessions with secure HTTPS cookies. If you enable two-factor authentication, keep the TOTP secret in a protected backup of your authenticator.

### Serve through HTTPS

Copy [`.env.example`](.env.example) to `.env`, set `UPDATE_ORIGIN` to your public HTTPS origin, and start Compose. Configure your reverse proxy to forward HTTPS traffic to `127.0.0.1:8088` and preserve the URL path and client `Origin` header. Allow up to five minutes for uploads and set a request body limit of at least 128 MiB for the default configuration. If you raise the service's global upload limit, raise the proxy limit to match. Browsers and devices use the configured HTTPS origin. The health check endpoint is `/healthz`.

| Environment variable | Purpose |
| --- | --- |
| `UPDATE_ORIGIN` | Public HTTPS origin for browsers and devices. The default is `http://localhost:8088`. Use a lowercase hostname and omit the path and default port. |
| `UPDATE_TRUSTED_PROXY_CIDR` | Optional. Specify only the address or smallest subnet of the trusted proxy directly connected to the service. Configure the proxy to overwrite `X-Real-IP`. When empty, rate limiting uses the directly connected IP address. |

Run `docker compose up -d --build` to build from source. Manage projects, clients, release history, and account settings in the web console. The data volume persists them.

### Use Docker installed through Snap

If a container fails to start with `exec /usr/local/bin/release-dispatcher: operation not permitted` and the kernel log contains both `profile="snap.docker.dockerd"` and `info="no new privs"`, load the Snap-specific Compose override. These messages indicate a known AppArmor restriction. [Docker Snap documentation](https://github.com/canonical/docker-snap#usage)

```sh
docker compose -f compose.yml -f compose.snap.yml up -d dispatcher
```

The override omits the service-level `no-new-privileges` setting. The container keeps its non-root user, default AppArmor profile, read-only root filesystem, and `cap_drop: ALL`. To keep `no-new-privileges`, install Docker Engine through apt and use the original Compose file. [Docker Engine installation instructions](https://docs.docker.com/engine/install/ubuntu/)

### Change the password or recover the administrator account

After signing in, select **Account security → Change password** in the top bar. Enter the current password and a new password of 14–256 bytes. If two-factor authentication is enabled, enter the verification code as well. The current session stays active and all other devices are signed out.

If you forget the password or lose access to your authenticator, run the following command from the Compose directory on the deployment host.

```sh
docker compose exec dispatcher release-dispatcher reset-admin
```

The command removes the administrator account and its two-factor authentication settings, signs out all sessions, and prints a new setup code. Within 10 minutes, open the console and use the code to create the administrator account again. The service can stay running. The data volume retains projects, credentials, signing keys, and release history.

### Back up and restore

The service can create a backup while releases and downloads continue. Run the following command from the Compose directory on the deployment host.

```sh
docker compose exec -T dispatcher release-dispatcher backup > rd-backup.tar
```

The backup contains a consistent database snapshot including device backups, the master key, and every artifact referenced by the snapshot. The master key can decrypt device backups, signing private keys and GitHub tokens, so keep the archive in a protected location. Keep `-T` to preserve the binary output. The command reports missing artifacts on standard error.

The restore commands overwrite the contents of the data volume.

```sh
docker compose stop dispatcher
docker compose run --rm -T --no-deps --entrypoint sh dispatcher -c 'rm -rf /data/* /data/.[!.]* && tar -x -C /data' < rd-backup.tar
docker compose start dispatcher
```

### Clean up unreferenced artifacts

When you delete or replace a draft, the service automatically removes artifact files once no release references them. If you upgraded from a version without automatic cleanup, run the following command once.

```sh
docker compose exec dispatcher release-dispatcher gc-artifacts
```

The command removes files with no version references and temporary files left by uploads interrupted more than 24 hours ago. It prints how much space it freed. The service can stay running.

## Create a project

1. Sign in and select **New project**. Choose a platform and architecture (chip model for ESP32). You can upload a Lua verification script for any project during setup. Android, Kindle Voyage, and ESP32 projects can also use built-in verification.
2. Open **Public signing key** and generate a key pair. The service encrypts the private signing key before storing it. Clients with automatic updates embed the raw public key in Base64 at build time to verify update manifests.
3. In **Clients**, issue a Client Key for each device. In **CI upload keys**, create a separate upload key for each CI workflow. The console shows a credential only once when you create it.
4. To publish manually, create a draft in **Releases**. Open the draft, upload the artifact, review it, and confirm publication. Kindle, ESP32, and desktop projects derive the build number from the tag. For Android, the tag without the `v` prefix must match the APK's `versionName`, and the build number must match its `versionCode`.

| Platform | Architecture | Artifact |
| --- | --- | --- |
| Windows | x64, ARM64 | Any single file |
| Linux | x64, ARM64 | Any single file |
| macOS | x64, ARM64 | Any single file |
| Android | ARM64, ARMv7, x64, x86 | APK |
| Kindle Voyage | ARMv7 | Static ELF |
| ESP32 | ESP32, S2, S3, C2, C3, C5, C6, C61, H2, P4 | Application firmware `.bin` |

Web and CI uploads for all projects share the single-file limit under **Global settings → Artifact uploads**. The default is 128 MiB.

Desktop artifacts keep their original filenames when downloaded from the release page or a share link. A published release keeps its artifact. If CI retries an available tag with the exact same artifact, the service returns the existing release.

### Project overview and release management

**Project overview** shows the update devices can currently get, the latest publication time, and pending drafts. In **Releases**, search by tag or build number and filter by status or source. Verify or download artifacts directly from the list. Release details also show links and artifact digests. Verification and downloads in the console require an administrator session.

Release history and release details show when an artifact was last downloaded via the console, a device, or a share link. Tracking starts when this feature is enabled.

Open **Artifact analysis** in release details to compare the current artifact with the previous published build in the same project, or choose another tag with an artifact as the baseline. APK and ZIP comparisons show compressed sizes by entry. ELF comparisons show sizes by section. APK analysis also shows the package name, versions, SDK, ABI, signature verification result, and certificate fingerprint. Expand the permissions section to see added, removed, and unchanged permissions.

You can edit draft notes, replace artifacts, and delete drafts. Deleting a draft removes its record and artifact association so you can reuse the tag and build number. **Project settings** lets you edit the project name and verification options and provides GitHub Actions and device configuration templates.

In **Project settings → Project management**, you can delete a project with no publication history and no device backups. Enter the project ID to confirm. Deletion removes the settings, credentials, and drafts and retains the activity log. You can archive projects with device backups or a publication history, even if all releases have been withdrawn.

Archiving pauses releases, device updates, share downloads, device backups and restores. Administrators can still view release history, download artifacts and manage backups. To restore a project, select **Archived** in **Project overview** and open its settings. Devices can then receive available releases, and downloads resume on share links that are still valid.

### Share release artifacts

Select **Share** next to an available release in **Releases**. Optionally enter an expiration time and an access code, then generate the link. Recipients can download using the link alone. If you set an access code, recipients must enter the 6–32 characters you chose, using ASCII letters or digits.

You can create multiple links for one release. Use the same dialog to view, copy, or revoke individual links. Links stop serving new downloads when they expire, are revoked, or their release is withdrawn. Creating or revoking a link adds an entry to the activity log.

### Artifact verification

You can enable built-in verification for Android, Kindle Voyage, and ESP32 under **Project settings → Edit settings**. It defaults to off for new projects. Existing projects keep their current settings.

- Kindle verification checks that the artifact is a static 32-bit ARM ELF and that its embedded version and public key match the project.
- Android verification requires the package name and the SHA-256 fingerprint of the APK signing certificate. Run `apksigner verify --print-certs <signed-apk>` to find the fingerprint. The service checks the APK's package name, project ABI, version, build number, and signature.
- ESP32 verification checks the application header, chip model, app descriptor, segment bounds, XOR checksum, and appended SHA-256. Upload the application image rather than a bootloader, partition table, filesystem, or merged flash image. The device verifies Secure Boot signatures and chip revision compatibility. Keep the version in your firmware code synchronized with its release tag.

Upload a UTF-8 Lua file for any project in **New project** or **Project settings → Project and verification → Edit settings**. The service checks the script's syntax on upload and runs the script during artifact uploads and manual verification. When both built-in verification and a script are enabled, the artifact must pass both. Desktop projects use the verification rules in their script. Release Dispatcher computes SHA-256 and MD5 while receiving the artifact. Signed update manifests use SHA-256.

If you replace the script, enable built-in verification, or change the APK package name or certificate, manually verify or upload existing drafts again. Manual verification recomputes the file digests and fills in missing MD5 values on older artifacts after they pass. Android, Kindle, and ESP32 projects can run built-in verification manually with no script configured. Manual Android verification requires the package name and certificate fingerprint.

#### Lua script API

Return `true` to pass verification or `return false, "reason"` to reject the artifact. An execution error, a limit violation, or a return value other than a boolean blocks publication.

| API | Description |
| --- | --- |
| `artifact.name`, `artifact.size`, `artifact.sha256`, `artifact.md5` | Filename, size in bytes, and SHA-256 and MD5 digests of the uploaded file. For a ZIP, the digests are for the entire archive. |
| `artifact.project`, `artifact.target`, `artifact.platform`, `artifact.arch` | Project ID, release target, platform, and architecture |
| `artifact.tag`, `artifact.build` | Version tag and build number |
| `artifact.read_chunk_bytes`, `artifact.read_budget_bytes` | Per-read and total read limits for this verification, in bytes |
| `artifact.read(offset, count)` | Read bytes from a zero-based offset. A read at the end of the file may return a shorter string. |
| `artifact.zip_has(path)`, `artifact.zip_read(path)` | Check for or read a ZIP entry by name. On read failure, the script receives `nil, reason`. |

```lua
if not artifact.zip_has("manifest.json") then
  return false, "ZIP is missing manifest.json"
end
return true
```

Scripts run in a separate Lua process on Linux with the base functions and the `string`, `table`, and `math` libraries. The host passes a read-only handle to the current artifact and its metadata. Filesystem access, commands, networking, and module loading are disabled. The default limits are 32 KiB for the script, four seconds for execution, 64 KiB per read, and 8 MiB read in total per verification.

### Global settings

In the sidebar, open **Global settings** to change limits for Lua runtime, script file size, each read and total bytes read, virtual address space headroom for the Lua process, ZIP entry count, and artifact upload size. Release Dispatcher keeps these settings in its database. Web uploads, CI uploads, and manual verification read the settings at the start of each operation. After you save a change, it applies to the next operation. Previously verified drafts remain eligible for publication.

The per-read limit applies to raw bytes and decompressed ZIP entries. If you lower the script file size limit, reduce the size of any existing script that exceeds it before it can run again.

### Device credentials and CI upload keys

**Clients** shows the purpose, creation time, revocation time, and most recent successful update check for each credential. A response with no available update still counts as a successful check. The service updates each credential's record at most once per minute. When you create a Kindle credential, you can copy a `calendar.conf` update configuration that includes it.

Under **Clients → Create clients in bulk**, generate numbered names such as `Device-001` from a prefix and starting number, or paste one name per line. Each batch accepts 1–100 clients and an optional shared note. If a name repeats in the batch or matches an active client in the project, the entire batch is rejected.

Select **Export Client Keys (CSV)** to save the names and plaintext keys for this batch. Store the file securely. Once you close the dialog, you cannot export the keys again. Assign one key per device. Devices that share a key also share their backup history.

Under **CI upload keys**, you can set an optional **CI platform** when you create or edit a key. Choose a suggestion such as GitHub Actions, GitLab CI, or Jenkins, or enter your own label. Release history and the activity log keep the platform recorded at upload time. When the key has no platform set, uploads with GitHub run metadata show **GitHub Actions** and other CI uploads show **CI**. All CI platforms use the same [upload API](#api).

Select **Rotate** on an existing key to create a replacement. The new key inherits the platform unless you change or clear it. Copy the new key and update the secret in your CI system. After a successful upload with the new key, refresh the list and select **Revoke old key** on the new key's entry. A new release or a retry with an identical artifact accepted by the service both count as successful uploads. The console reveals the new key only when you create it.

You can select **Delete** to hide revoked device credentials and CI upload keys from the credential list. The service retains the activity log and key rotation history.

### Revoke a signing key

**Public signing key** shows the active Ed25519 public key's SHA-256 fingerprint and creation time, along with its revocation history. Select **Revoke signing key**, review the releases that will be withdrawn, and enter the project ID to confirm. The service disables the current key pair and withdraws all available releases for that project. If artifact verification is enabled, upload draft artifacts again before publishing them.

To resume updates, generate a new key pair, rebuild clients with the new public key, and manually install them on the devices before publishing new releases. Clients that are already installed continue to trust the old embedded public key.

## Withdraw a release

Select the relevant tag in **Releases** and click **Withdraw now**. Review the release that devices will see after withdrawal, enter an optional reason, and confirm. New update checks return the available release with the highest build number. If all releases have been withdrawn, update checks return HTTP 204. Device requests for withdrawn artifacts return HTTP 404. Administrators can still view release history and download artifacts to troubleshoot.

The service reserves the withdrawn tag and build number. Retrying that tag from CI returns HTTP 409. To update devices already using the withdrawn release, publish a higher build number. Devices handle transfers that already started and any artifacts they downloaded earlier.

## Activity log

Open **Activity log** in the sidebar to filter by project ID, action, or date. The list shows the timestamp, target, source, actor, and result. For CI releases, the upload key's name and ID identify the actor. Activity covers publications, verification failures, withdrawals, credential rotation and revocation, signing key changes, and project settings changes. Plaintext credentials and private keys are excluded from the log.

Usage tracking and the activity log begin collecting data when enabled. Older credentials or keys that are still active may show no timestamp for their first use or creation. Their current fingerprints remain visible where applicable.

## GitHub Actions

### View build status in Release Dispatcher

In **Project settings → GitHub Actions build status**, enter the GitHub repository (`owner/repo`) and the workflow filename or ID. Optionally enter a release tag prefix to filter push runs by ref name. Leave the prefix blank to see recent runs of that workflow. Public repositories can be read anonymously. For a private repository, provide a fine-grained GitHub token with only `Actions: Read` access to that repository. Release Dispatcher encrypts the token before storing it.

| Project | Workflow | Release tag prefix |
| --- | --- | --- |
| Kindle Voyage | `release-kv-app.yml` | `kv-app-v` |
| Android | `android-release.yml` | `android-v` |

Expand the **Source** column in release history or open release details to see the GitHub Actions run and commit. Release Dispatcher links uploads to runs using the repository, run ID, and attempt number recorded by the upload action. Recent runs with no matching release appear in a collapsible section at the bottom of release history. Active runs refresh about every 30 seconds. CI releases without a platform label or GitHub run metadata show **CI**.

### Publish or upgrade the service image

Push `release-dispatcher-vMAJOR.MINOR.PATCH` to build and publish `linux/amd64` and `linux/arm64` images to `sydneymrcat/release-dispatcher` on Docker Hub. Stable releases get the corresponding version tag and `latest`. A prerelease tag such as `release-dispatcher-v1.2.3-rc.1` publishes only that version tag. You can also run **build-release-dispatcher** manually with an image tag. Under **Settings → Secrets and variables → Actions → Repository secrets** in the new repository, set `DOCKERHUB_USERNAME` to your Docker Hub username and `DOCKERHUB_TOKEN` to a personal access token with Read & Write access. The account needs permission to push to `sydneymrcat/release-dispatcher`.

### Use the upload action in another repository

After building the artifact, call this project's upload action from the same job.

```yaml
- name: Publish to Release Dispatcher
  uses: SydneyOwl/release-dispatcher@v2
  with:
    origin: ${{ vars.UPDATE_ORIGIN }}
    project: ${{ vars.UPDATE_PROJECT }}
    upload_key: ${{ secrets.UPDATE_UPLOAD_KEY }}
    tag: ${{ steps.version.outputs.tag }}
    artifact: dist/app.zip
```

Set `origin` to your Release Dispatcher HTTPS origin and `project` to the project ID. Use a CI upload key issued in the project console as `upload_key`. Use the `vMAJOR.MINOR.PATCH` format for `tag`. Set `artifact` to an absolute path or a path relative to the calling GitHub workspace. Android APKs also need `build`, which must match the APK's `versionCode`.

Push this project to GitHub and publish a `v2` tag containing `action.yml` before pushing or running the client workflow that references it. If this project is private, grant the calling repository access under **Settings → Actions → General → Access** and check that the caller's Actions policy permits this action. Use `v2` for the action and `release-dispatcher-vMAJOR.MINOR.PATCH` to build the service image.

### Kindle and Android artifacts

Owl Assistant's Kindle and Android workflows build artifacts in the repository containing the client source and upload them to this service. Set the following variables and secrets in the `owl-assistant` repository.

| Location | Name | Value |
| --- | --- | --- |
| Variables | `UPDATE_ORIGIN` | Update service HTTPS origin |
| Variables | `KINDLE_UPDATE_PROJECT` | Kindle project ID |
| Variables | `KINDLE_UPDATE_PUBLIC_KEY` | Raw Kindle public key in Base64 |
| Variables | `ANDROID_UPDATE_PROJECT` | Android project ID |
| Variables | `ANDROID_UPDATE_PUBLIC_KEY` | Raw Android public key in Base64 |
| Secrets | `KINDLE_UPDATE_UPLOAD_KEY` | Kindle project's CI upload key |
| Secrets | `ANDROID_UPDATE_UPLOAD_KEY` | Android project's CI upload key |

Push `kv-app-vMAJOR.MINOR.PATCH` or `android-vMAJOR.MINOR.PATCH` to publish. Android continues to use the existing APK signing configuration and uses the workflow run number as `versionCode`. [APK signing instructions](https://github.com/SydneyOwl/owl-assistant/blob/master/docs/android-release.md)

## Device setup

In Kindle's `calendar.conf`, `url` and `client_key` are for Calendar. Set `update_url`, `update_project`, and `update_client_key` for Release Dispatcher. [kv-app documentation](https://github.com/SydneyOwl/owl-assistant/blob/master/backend_services/kindle-calendar/kindle/kv-app/README.md)

On the Android startup screen, tap the gear icon and save the device Client Key issued for the update project. After entering the app, open **Settings → App updates**, check for an update, and tap **Download and install**. Android may ask you to allow OwlAssistant to install apps. If prompted, grant the permission, then return to the dialog and tap **Install update**.

### ESP32 OTA (Arduino / PlatformIO)

1. Create an ESP32 project, select its chip model, enable built-in verification, and generate its signing key, device Client Key, and CI upload key. Use separate projects for boards with different flash sizes or partition layouts.
2. Use a partition table with `otadata` and two application slots large enough for your firmware. Install the initial firmware with update code over USB.
3. Follow the [PlatformIO example](examples/esp32-ota/README.md) to configure Wi-Fi, the HTTPS origin, project ID, device Client Key, and server root CA. It uses Arduino `HTTPUpdate` and restarts after success. TLS validation requires an accurate device clock.
4. Update the firmware version to match the RD tag, rebuild, and upload the application image. In PlatformIO this is usually `.pio/build/<environment>/firmware.bin`; Arduino IDE exports `<sketch>.ino.bin`. Tag `v1.2.3` maps to build `1002003`. Do not upload `.merged.bin` as OTA firmware.

Send `GET /api/v1/projects/{project}/ota?current_build=1002003` with `Authorization: Bearer <Client Key>`. A higher available build returns the raw image with `Content-Length`, `X-MD5`, `X-SHA256`, `X-Release-Tag`, and `X-Release-Build`. No higher build, an archived project, or all releases withdrawn returns 304. A missing or invalid build returns 400; invalid credentials return 401. Build numbers use `major × 1000000 + minor × 1000 + patch`, with each component from 0 to 999.

ESP-IDF `esp_https_ota` can use the same endpoint. Devices supply their own networking; H2 and P4 require external connectivity. Direct OTA authenticates the server through HTTPS, with digests for integrity. To verify RD's Ed25519 signatures, fetch `latest`, verify the original Base64-decoded manifest bytes and its project, target, and build, then download that fixed build and verify its size and SHA-256. Use the fixed-build artifact endpoint for downloads spanning multiple requests so a new release cannot change the image between requests.

The existing CI upload Action supports ESP32: point `artifact` to the application `.bin` and omit `build`. Project settings include a copyable device request template.

## Device backups and restore

Enable backups in **Device backups → Backup settings** or **Project settings → Device backups**. Backups start disabled for new and existing projects. The service saves only explicit backup uploads. Ordinary configuration changes, update checks and OTA downloads never trigger backups.

- Issue a separate Client Key to each device. A device can access only the backups of its original key in that project. Devices sharing a key share a history. A replacement key cannot retrieve backups after loss or revocation. CI upload keys have no access.
- The default file limit is **1 MiB** (adjustable from 1 to 16 MiB), independent of the artifact limit. Each device retains **10 backups** by default (1–20). Consecutive identical files reuse the latest record, including its timestamp and note, unless you turn off deduplication.
- By default, saving a new backup removes the oldest entries above the limit for that device. Lowering the limit leaves current records in place until the next new backup. Disable automatic cleanup to reject new backups when full.
- Administrators can filter devices in **Device backups** or open a device's history from **Clients** to inspect metadata, download files and confirm deletions. Disabling backups, archiving a project, revoking or hiding a key preserves the files. The **Activity log** records uploads, skipped duplicates, downloads, deletion, automatic cleanup and settings changes. A download records delivery of a file. Only the device can apply it.

The service encrypts file bytes with AES-GCM in SQLite, binding the project, credential ID and backup ID as authenticated data. Metadata such as filenames, versions, notes, sizes and SHA-256 digests remains readable. Exclude secrets from both the file and its metadata, including `update_client_key` in `calendar.conf`. Administrators can download decrypted files.

### Device backup API

All paths below are relative to `/api/v1/projects/{project}`. Send `Authorization: Bearer <Client Key>` with every request.

| Method and path | Result |
| --- | --- |
| `POST /backups` | Send one nonempty file as the raw body. Returns 201 and metadata on creation, or 200 with `duplicate: true` when reusing the latest record. |
| `GET /backups` | Returns the device's history in `items`, newest first. An empty history returns an empty array. |
| `GET /backups/latest` | Metadata of the latest backup. |
| `GET /backups/latest/download` | Download the latest file. |
| `GET /backups/{id}/download` | Download a specific backup. |

Send JSON, INI, YAML, ZIP, binary or custom files. The service preserves the bytes without parsing or unpacking them. `Content-Type` defaults to `application/octet-stream`. Omit multipart framing, Base64 wrapping and `Content-Encoding`. Optional headers use percent-encoded UTF-8 for `X-Backup-Filename` (no path, up to 255 bytes), `X-Software-Version` and `X-Config-Version` (80 characters each), and `X-Backup-Note` (240 characters). Send `X-SHA256` to verify the upload against a hex digest of the original bytes.

Metadata includes `id`, `created` (Unix seconds), `filename`, `contentType`, `size` (bytes), `sha256` (hex), `softwareVersion`, `configVersion` and `note`. Downloads return raw bytes with `X-Backup-ID`, `X-SHA256` and `Content-Length`. Select a record and download by ID to keep the selection stable. Check size, SHA-256 and format compatibility before replacing local settings. Keep the original device credential.

Invalid data or digests return 400, invalid credentials 401, disabled backups 403, and missing backups 404. Archived projects and full histories with cleanup disabled return 409. Oversized files return 413 and unsupported transfer formats 415. For 429 responses, retry after the interval in `Retry-After`.

### Run the device example

Use Node.js 22 or later. Set `UPDATE_ORIGIN`, `UPDATE_PROJECT` and `UPDATE_CLIENT_KEY` in the device's environment. Run the [example](examples/device-backup.mjs) from the repository root.

```sh
node examples/device-backup.mjs upload settings.json
node examples/device-backup.mjs list
node examples/device-backup.mjs restore latest restored.json
```

Replace `latest` with a backup `id` to select a specific version. The example writes a new file by default. To replace an existing file, append `--replace` to stage a temporary file in the same directory and rename it into place. Optional environment variables are `SOFTWARE_VERSION`, `CONFIG_VERSION`, `BACKUP_NOTE` and `BACKUP_CONTENT_TYPE`. Setting `CONFIG_VERSION` also rejects restores with a different config version. Add application-specific validation before applying the file on a real device.

## API

Devices authenticate with `Authorization: Bearer <Client Key>`.

- `GET /api/v1/projects/{project}/latest` returns the Base64-encoded signed manifest and Ed25519 signature. If no releases are available, it returns HTTP 204.
- `GET /api/v1/projects/{project}/releases/{build}/artifact` downloads the artifact for an available build.
- `GET /api/v1/projects/{project}/ota?current_build={build}` downloads a higher ESP32 application build, or returns 304 when none is available. Supports HEAD and Range; use fixed-build artifact URLs for downloads spanning multiple requests.

CI platforms use `Authorization: Bearer <API Key>` and `Content-Type: application/octet-stream` to upload an artifact and publish it with `POST /api/v1/projects/{project}/releases/{tag}`. Android requests also include `X-Release-Build`. You can supply a percent-encoded UTF-8 filename with `X-Artifact-Filename`. Both Owl Assistant workflows use this project's publishing action.

Use `POST /api/admin/projects/{project}/releases/{tag}/withdraw` to withdraw a release. It requires an administrator session and a same-origin `Origin` header. Repeated requests return the same withdrawal record.

## Project layout

- `cmd/release-dispatcher` contains the service entry point, deployment configuration, and startup flow.
- `internal/httpapi` contains routes, authentication, project and release endpoints, and artifact verification.
- `internal/store` contains GORM models, queries, and transactions.
- `web` contains the Vue web console.

To build the service locally, run `go build ./cmd/release-dispatcher` from the repository root.

## License

This project uses The Unlicense. The software is provided as is. See [LICENSE](LICENSE) for the warranty disclaimer and limitation of liability.
