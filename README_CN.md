# Release Dispatcher

[English](README.md) · 简体中文

自托管的软件发布和更新服务。用网页或 CI 平台发布产物，为设备提供带签名的更新清单，也能用分享链接分发指定版本。支持 Android、Kindle Voyage、ESP32 OTA 以及 Windows、Linux 和 macOS。服务以单个容器部署，数据库和产物存放在 `/data`，各项目使用各自的凭据和签名密钥。

- [部署与首次设置](#部署)
- [建立项目和管理版本](#在后台建立项目)
- [GitHub Actions](#github-actions)
- [设备备份与恢复](#设备备份与恢复)
- [设备设置](#设备设置)与 [API](#接口)
- [许可证](#许可证)

## 界面截图

以下截图使用演示数据。

![项目总览，显示 Android 和 Kindle 项目的当前版本与签名状态](docs/screenshots/project-overview.jpg)

<details>
<summary>版本发布与 GitHub Actions 运行</summary>

![版本发布列表，显示产物校验结果、发布来源及对应的 GitHub Actions 运行](docs/screenshots/release-history.jpg)

</details>

<details>
<summary>项目设置与 GitHub Actions 绑定</summary>

![项目设置页，显示项目校验、设备配置、工作流绑定及上传配置](docs/screenshots/project-settings.jpg)

</details>

## 部署

在本目录直接启动，浏览器打开 `http://localhost:8088`。

```sh
docker compose up -d
```

如需固定镜像版本，修改 `compose.yml` 中 `image:` 的标签。

默认端口只绑定部署主机的回环地址。首次启动时，服务会生成主密钥并存入持久卷的 `/data/master-key`，文件权限为 `0600`。重建容器时会复用该密钥。备份时请一起保留数据库、产物和主密钥，并使用支持 SQLite 的一致性快照或在停止写入后备份整个卷。已有数据库的主密钥缺失时，服务会停止启动，直到从备份恢复密钥。

### 首次创建管理员

容器首次启动会在日志中输出 `Administrator setup code`。在部署主机的 Compose 目录查看日志，将最新的初始化码填到后台 **创建管理员** 页面，再设置用户名和密码。

```sh
docker compose logs dispatcher
```

初始化码有效期为 10 分钟。过期后可执行 `docker compose restart dispatcher`，容器启动时会打印新码并让旧码失效。创建管理员后会直接进入后台，后续启动会跳过初始化码生成。

公开部署的管理员会话使用 HTTPS 安全 Cookie。开启两步验证时，请把 TOTP 密钥保存在受保护的验证器备份中。

### 通过 HTTPS 对外提供服务

将本目录的 [`.env.example`](.env.example) 复制为 `.env`，把 `UPDATE_ORIGIN` 改成实际 HTTPS 地址，然后启动 Compose。将反向代理的 HTTPS 流量转发到 `127.0.0.1:8088`，保留 URL 路径和客户端 `Origin`，允许最长 5 分钟的上传和足够大的请求体。默认需允许 128 MiB。调高全局上传上限时，也要相应调整代理。浏览器和设备都使用配置的 HTTPS 地址，健康检查路径为 `/healthz`。

| 环境变量 | 用途 |
| --- | --- |
| `UPDATE_ORIGIN` | 浏览器和设备对外使用的 HTTPS origin。默认是 `http://localhost:8088`。填写小写域名，省略路径和默认端口。 |
| `UPDATE_TRUSTED_PROXY_CIDR` | 可选。仅填写直接连接服务的可信代理地址或最小网段，并让代理覆盖 `X-Real-IP`。留空时按直连地址限流。 |

可用 `docker compose up -d --build` 从源码构建。项目、客户端、发布记录和账号设置通过后台管理，保存在数据卷中。

### 使用 Snap 安装的 Docker

如果容器启动时报 `exec /usr/local/bin/release-dispatcher: operation not permitted`，内核日志里同时出现 `profile="snap.docker.dockerd"` 和 `info="no new privs"`，这是 Docker Snap 已知的 AppArmor 限制。可以为此服务加载 Snap 专用覆盖文件。[Docker Snap 说明](https://github.com/canonical/docker-snap#usage)

```sh
docker compose -f compose.yml -f compose.snap.yml up -d dispatcher
```

这个覆盖文件省略了服务级的 `no-new-privileges`。容器仍以普通用户运行，保留默认 AppArmor 配置、只读根文件系统和 `cap_drop: ALL`。需要保留 `no-new-privileges` 时，可以用 Docker Engine 的 apt 安装方式和原始 Compose 文件部署。[Docker Engine 安装说明](https://docs.docker.com/engine/install/ubuntu/)

### 修改密码和找回管理员

登录后点顶栏的 **账号安全 → 修改密码**，输入当前密码和新密码（14–256 字节）。已开启两步验证时还需填写验证码。修改后当前登录保留，其他设备上的登录会退出。

忘记密码或丢失验证器时，在部署主机的 Compose 目录执行：

```sh
docker compose exec dispatcher release-dispatcher reset-admin
```

命令会删除管理员账号及其两步验证设置，退出所有登录，并输出新的初始化码。服务无需重启。在 10 分钟内打开后台，用该初始化码重新创建管理员即可。项目、凭据、签名密钥和发布记录不受影响。

### 备份和恢复

服务运行时即可备份，备份期间的发版和下载不受影响。在部署主机的 Compose 目录执行：

```sh
docker compose exec -T dispatcher release-dispatcher backup > rd-backup.tar
```

备份包含数据库的一致性快照（含设备备份）、主密钥和快照引用的全部产物。主密钥可以解开设备备份、签名私钥和 GitHub Token，请把备份文件存放在受保护的位置。`-T` 不可省略，否则终端会破坏二进制输出。备份时缺失的产物会在标准错误中给出警告。

恢复会覆盖数据卷中的全部现有数据：

```sh
docker compose stop dispatcher
docker compose run --rm -T --no-deps --entrypoint sh dispatcher -c 'rm -rf /data/* /data/.[!.]* && tar -x -C /data' < rd-backup.tar
docker compose start dispatcher
```

### 清理未引用的产物文件

删除或替换草稿时，服务会自动删除不再被任何版本引用的产物文件。早期版本不会自动清理，升级后可以执行一次：

```sh
docker compose exec dispatcher release-dispatcher gc-artifacts
```

命令会删除没有版本引用的产物文件，以及 24 小时前中断上传留下的临时文件，并输出释放的空间。服务无需停止。

## 在后台建立项目

1. 登录后点 **新建项目**，先选平台，再选架构（ESP32 选择芯片型号）。所有项目均可在创建时上传 Lua 校验脚本。Android、Kindle Voyage 和 ESP32 还可按需启用内置校验。
2. 在 **签名公钥** 生成项目密钥对。签名私钥由服务加密保存。接入自动更新的客户端在构建时嵌入 **原始公钥（Base64）**，用于验证更新清单。
3. 在 **客户端** 为每台设备签发 Client Key。在 **CI 上传密钥** 为每个 CI 工作流签发独立的上传密钥。凭据仅在创建时显示一次。
4. 手动发版时，先在 **版本发布** 新建草稿，再在草稿详情上传产物、检查并确认发布。Kindle、ESP32 和桌面项目由 Tag 自动计算构建号。Android 的 Tag 去掉前缀 `v` 后须与 APK 的 `versionName` 一致，构建号须与 APK 的 `versionCode` 一致。

| 平台 | 架构 | 产物 |
| --- | --- | --- |
| Windows | x64、ARM64 | 任意单个文件 |
| Linux | x64、ARM64 | 任意单个文件 |
| macOS | x64、ARM64 | 任意单个文件 |
| Android | ARM64、ARMv7、x64、x86 | APK |
| Kindle Voyage | ARMv7 | 静态 ELF |
| ESP32 | ESP32、S2、S3、C2、C3、C5、C6、C61、H2、P4 | 应用固件 `.bin` |

所有项目的网页和 CI 上传共用 **全局设置 → 产物上传** 的单文件上限，默认 128 MiB。

桌面产物可从版本页或分享链接下载，下载时沿用上传的文件名。已发布版本的产物固定。仍在架的 Tag 以完全相同的产物从 CI 重试时返回已有发布。

### 项目总览和版本管理

**项目总览**显示设备当前可获取的更新、最近发布时间和待处理草稿。**版本发布**支持按 Tag 或构建号搜索，并按状态、来源筛选。可以从列表直接校验和下载产物。详情页还提供链接和产物摘要。后台校验和下载需要管理员登录。

发布记录和版本详情显示该产物的上次下载时间，涵盖后台、设备和分享链接的下载。时间从启用此功能后开始记录。

在版本详情的 **产物分析** 可以按需比较当前产物和同项目上一个已发布构建，也可以从下拉框选择有产物的其他基准 Tag。APK 和 ZIP 按条目比较压缩体积，ELF 按文件中的段体积比较。APK 还可查看包名、版本、SDK、ABI、签名验证结果和证书指纹。展开权限区可查看每项权限的新增、移除或保留状态。

草稿支持编辑说明、替换产物和删除。删除草稿会移除记录和产物关联，允许重新使用该 Tag 和构建号。**项目设置**提供项目名称和校验编辑，以及 GitHub Actions 和设备配置模板。

在 **项目设置 → 项目管理**，从未发布过版本且没有设备备份的项目可以删除。输入项目标识确认后，项目设置、凭据和草稿会被移除，操作记录会保留。有过发布或仍有设备备份的项目可归档，全部版本已下架时也适用。

归档会暂停发版、设备更新、分享下载以及设备端备份与恢复。管理员仍可查看发布历史、下载产物和管理备份。在 **项目总览** 切换到 **已归档**，打开项目设置即可恢复。恢复后，设备可继续获取在架版本，仍有效的分享链接也会恢复下载。

### 分享发布产物

在 **版本发布** 的在架版本旁点 **分享**，可选填到期时间和提取码，再生成链接。收件人打开链接即可下载，无需后台账号或设备 Client Key。设置提取码后，收件人须输入对应的 6–32 位英文字母或数字。

一个版本可以生成多个链接。在同一弹窗查看、复制或撤销指定链接。到期、撤销或版本下架后，链接停止提供新的下载。创建和撤销会写入操作记录。

### 产物校验

Android、Kindle Voyage 和 ESP32 的内置校验开关在 **项目设置 → 编辑设置**。新项目默认关闭，已有项目沿用原设置。

- 开启 Kindle 校验时，服务检查产物是否为静态 32 位 ARM ELF，以及内置版本和公钥是否与项目匹配。
- 开启 Android 校验时，需在项目中填写包名和 APK 签名证书的 SHA-256 指纹。可用 `apksigner verify --print-certs <现有已签名 APK>` 查看证书指纹。服务会检查 APK 的包名、项目要求的 ABI、版本、构建号和签名。
- 开启 ESP32 校验时，服务检查应用镜像头、芯片型号、应用描述符、分段边界、XOR 校验和及镜像附带的 SHA-256。上传应用固件，不要上传 bootloader、分区表、文件系统或合并烧录镜像。Secure Boot 签名和芯片修订版兼容性由设备验证。固件版本由设备代码维护，须与发布 Tag 同步。
所有项目都可以在 **新建项目** 或 **项目设置 → 项目和校验 → 编辑设置** 上传一个 UTF-8 Lua 文件。上传脚本时先检查语法，之后上传产物和手动校验时会执行脚本。内置校验与脚本同时开启时，两项都须通过。桌面项目的校验规则由脚本决定。RD 在接收产物时流式计算 SHA-256 和 MD5。签名更新清单使用 SHA-256。

替换脚本、开启内置校验或更改 APK 包名与证书后，已有草稿须手动重新校验或上传。手动校验会重新计算文件摘要，通过后会补齐旧产物的 MD5。Android、Kindle 和 ESP32 在未配置脚本时也可单独手动执行内置校验。手动校验 Android 需要包名和证书指纹。

#### Lua 脚本接口

脚本以 `return true` 通过校验，或用 `return false, "原因"` 拒绝产物。未返回布尔值、执行报错和超限都会阻止发布。

| 接口 | 内容 |
| --- | --- |
| `artifact.name`、`artifact.size`、`artifact.sha256`、`artifact.md5` | 文件名、字节数，以及整个上传文件的 SHA-256 和 MD5。ZIP 的摘要对应整个压缩包。 |
| `artifact.project`、`artifact.target`、`artifact.platform`、`artifact.arch` | 项目标识、发布目标、平台和架构 |
| `artifact.tag`、`artifact.build` | 版本 Tag 和构建号 |
| `artifact.read_chunk_bytes`、`artifact.read_budget_bytes` | 本次校验的单次和累计读取上限，以字节计 |
| `artifact.read(offset, count)` | 从零基偏移读取字节，读到文件末尾时可返回更短的字符串 |
| `artifact.zip_has(path)`、`artifact.zip_read(path)` | 按名称检查或读取 ZIP 中的文件项，读取失败时返回 `nil, 原因` |

```lua
if not artifact.zip_has("manifest.json") then
  return false, "ZIP 缺少 manifest.json"
end
return true
```

脚本由 Linux 上的独立 Lua 进程执行，可用基础函数以及 `string`、`table`、`math`。宿主只传入当前产物的只读句柄与元数据，不开放文件系统、命令、网络或模块加载接口。默认脚本上限为 32 KiB，执行上限为 4 秒，单次读取上限为 64 KiB，每轮合计可读取 8 MiB。

### 全局设置

管理员可在侧栏 **全局设置** 修改 Lua 运行时间、脚本文件上限、单次和累计读取量、子进程虚拟地址空间余量、ZIP 条目数和产物上传上限。设置保存在 RD 数据库中。网页上传、CI 上传及手动校验会在开始时读取一份设置，保存后从下一次操作起生效。已经校验通过的草稿可以继续发布。

单次读取上限同时适用于原始字节读取和 ZIP 条目解压。降低脚本文件上限后，超过新上限的已有脚本也需要缩小才能再次执行。

### 设备凭据和 CI 上传密钥

**客户端**显示凭据的用途、创建和撤销时间，以及最近一次成功检查更新的时间。服务返回无可用更新也算一次成功检查，每个凭据的记录最多每分钟更新一次。创建 Kindle 设备凭据后，可直接复制包含该凭据的 `calendar.conf` 更新配置。

在 **客户端 → 批量创建客户端** 中，可以按前缀和起始编号生成名称（如 `设备-001`），也可以每行粘贴一个名称。每批可创建 1–100 个客户端，可填写统一的用途备注。批内名称重复或与项目中已启用的客户端重名时，整批都不会创建。

创建成功后，点击 **导出 Client Key（CSV）** 保存本批次的客户端名称和明文 Key。请妥善保管文件，关闭窗口后无法再次导出。请为每台设备分配独立的 Key，共用 Key 的设备会共用备份历史。

在 **CI 上传密钥** 新建或编辑密钥时，可选填 **CI 平台**。可以选择 GitHub Actions、GitLab CI、Jenkins 等常用名称，也可以自定义。发布记录和操作日志保留上传时记录的平台。未设置平台时，带 GitHub 运行信息的上传显示 **GitHub Actions**，其他 CI 上传显示 **CI**。各平台都使用同一个[上传接口](#接口)。

对旧密钥选择 **轮换** 来创建替换密钥。平台默认继承，也可以修改或清空。复制新密钥并更新 CI 平台中的机密变量。使用新 Key 成功上传后，刷新列表，从新 Key 的记录点击 **撤销旧 Key**。全新发布或服务接受的相同产物重试都算成功。Key 明文只在创建成功时显示一次。

已撤销的设备凭据和 CI 上传密钥 可点击 **删除**，从凭据列表隐藏。操作记录和 Key 轮换历史会保留。

### 撤销签名密钥

**签名公钥**显示当前 Ed25519 公钥的 SHA-256 指纹和生成时间，也可以查看撤销历史。在此页点击 **撤销签名密钥**，查看会被下架的版本，再输入项目标识确认。确认后，服务会停用当前密钥对并下架该项目的所有在架版本。已启用产物校验的项目需要重新上传草稿产物才能发布。

要恢复更新，生成新密钥对，用新公钥重新构建客户端并手动安装到设备，再发布后续版本。旧客户端仍信任内置的旧公钥，服务端撤销无法改变已经安装的客户端。

## 下架版本

在 **版本发布** 选中对应 Tag，点击 **立即下架**，查看下架后设备可检查到的版本，填写可选的原因并确认。确认后，新的更新检查会返回构建号最高的仍在架版本。所有版本均下架时，检查返回 204。设备请求下载已下架的产物会收到 404。管理员仍可在后台查看发布记录并下载产物排查问题。

已下架的 Tag 和构建号保留，CI 重试同一 Tag 会返回 409。已安装该版本的设备需要发布更高构建号才能继续更新。已经开始的传输和设备本地已有的产物仍由设备处理。

## 操作记录

侧栏的 **操作记录** 可以按项目标识、操作和日期筛选。页面列出操作时间、对象、来源、操作者和结果。CI 发版使用上传密钥的名称和 ID 标识操作者。记录包括发版、产物校验拒绝、下架、凭据轮换和撤销、签名密钥变更及项目设置修改。记录不保存凭据明文或私钥。

使用时间和操作记录从启用此功能时开始收集。之前生成但仍生效的签名密钥可以查看当前指纹，生成时间可能显示为暂无记录。

## GitHub Actions

### 在 RD 查看构建状态

打开 **项目设置 → GitHub Actions 构建状态**，填入 GitHub 仓库（`owner/repo`）和 Workflow 文件名或编号。可填写发布 Tag 前缀，按 push 运行的引用名筛选。留空时显示该 Workflow 的近期运行。公开仓库可匿名读取。私有仓库使用仅授予目标仓库 `Actions: Read` 的细粒度 GitHub Token，RD 在服务端加密保存。

| 项目 | Workflow | 发布 Tag 前缀 |
| --- | --- | --- |
| Kindle Voyage | `release-kv-app.yml` | `kv-app-v` |
| Android | `android-release.yml` | `android-v` |

发布记录的 **来源** 列可展开对应的 GitHub Actions 运行和提交，版本详情也可展开查看。RD 按上传脚本记录的仓库、运行 ID 和重跑次数关联产物。尚无对应发布的近期运行集中在发布记录底部的折叠区，运行中的任务约每 30 秒刷新。没有平台标签和 GitHub 运行信息的 CI 发布显示 **CI**。

### 升级服务镜像

推送 `release-dispatcher-vMAJOR.MINOR.PATCH` 会构建并发布 `linux/amd64` 和 `linux/arm64` 镜像到 Docker Hub 的 `sydneymrcat/release-dispatcher`，同时添加对应版本和 `latest`。预发布 Tag（例如 `release-dispatcher-v1.2.3-rc.1`）只发布其版本标签。也可以手动运行 **build-release-dispatcher** 并指定镜像标签。在新仓库的 **Settings → Secrets and variables → Actions → Repository secrets** 配置 `DOCKERHUB_USERNAME`（Docker Hub 用户名）和 `DOCKERHUB_TOKEN`（有 Read & Write 权限的 Docker Hub 个人访问令牌，账号需要能推送到 `sydneymrcat/release-dispatcher`）。

### 在其他仓库使用上传 Action

把产物构建好后，在同一个作业中调用本项目的上传 Action。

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

`origin` 填 Release Dispatcher 的 HTTPS origin，`project` 填项目标识，`upload_key` 使用项目后台签发的 CI 上传密钥。`tag` 使用 `vMAJOR.MINOR.PATCH`。`artifact` 支持绝对路径或相对调用方 GitHub 工作区的路径。Android APK 还需传 `build`，其值必须与 APK 的 `versionCode` 一致。

先推送本项目到 GitHub，并发布包含 `action.yml` 的 `v2` 标签，再推送或运行引用该标签的客户端工作流。如果本项目使用私有仓库，需在 **Settings → Actions → General → Access** 授权调用方仓库访问，并确认调用方的 Actions 策略允许使用此 Action。`v2` 用于 Action，构建服务镜像时使用 `release-dispatcher-vMAJOR.MINOR.PATCH`。

### Kindle 和 Android 产物

Owl Assistant 的 Kindle 和 Android 工作流在客户端源码所在仓库构建产物并上传到本服务。下表配置在 `owl-assistant` 仓库。

| 位置 | 名称 | 内容 |
| --- | --- | --- |
| Variables | `UPDATE_ORIGIN` | 升级服务 HTTPS origin |
| Variables | `KINDLE_UPDATE_PROJECT` | Kindle 项目标识 |
| Variables | `KINDLE_UPDATE_PUBLIC_KEY` | Kindle 项目的原始公钥（Base64） |
| Variables | `ANDROID_UPDATE_PROJECT` | Android 项目标识 |
| Variables | `ANDROID_UPDATE_PUBLIC_KEY` | Android 项目的原始公钥（Base64） |
| Secrets | `KINDLE_UPDATE_UPLOAD_KEY` | Kindle 项目的 CI 上传密钥 |
| Secrets | `ANDROID_UPDATE_UPLOAD_KEY` | Android 项目的 CI 上传密钥 |

推送 `kv-app-vMAJOR.MINOR.PATCH` 或 `android-vMAJOR.MINOR.PATCH` 发版。Android 继续使用[现有的 APK 签名配置](https://github.com/SydneyOwl/owl-assistant/blob/master/docs/android-release.md)，工作流运行编号继续用作 `versionCode`。

## 设备设置

Kindle 的 `calendar.conf` 中，`url` 和 `client_key` 对应 Calendar，`update_url`、`update_project` 和 `update_client_key` 对应更新中心。详见 [kv-app 文档](https://github.com/SydneyOwl/owl-assistant/blob/master/backend_services/kindle-calendar/kindle/kv-app/README.md)。

在 Android 启动页点齿轮，保存升级项目签发的设备 Client Key。进入应用后打开 **设置 → 应用更新**，在弹窗中检查更新，再点 **下载并安装**。首次安装时，系统可能要求允许 OwlAssistant 安装应用，授权后返回弹窗点 **安装更新**。

### ESP32 OTA（Arduino / PlatformIO）

1. 新建 ESP32 项目，选择实际芯片型号，启用内置产物校验，生成项目签名密钥以及设备 Client Key 和 CI 上传密钥。不同开发板、Flash 容量或分区布局的固件请分别建项目。
2. 使用支持 OTA 的分区表，包含 `otadata` 和两个足够大的应用分区。首次通过 USB 安装具有更新代码的固件。
3. 参考 [PlatformIO 示例](examples/esp32-ota/README.md)，配置 Wi-Fi、服务 HTTPS origin、项目标识、设备 Client Key 和服务器根 CA。示例使用 Arduino `HTTPUpdate`，成功更新后重启。TLS 校验前需要正确的设备时间。
4. 每次发版同步修改固件中的版本号和 RD Tag，重新编译并上传应用固件。PlatformIO 的应用镜像通常为 `.pio/build/<环境>/firmware.bin`；Arduino IDE 导出的应用文件为 `<sketch>.ino.bin`。例如 `v1.2.3` 对应构建号 `1002003`。不要把 `.merged.bin` 当作 OTA 固件。

设备请求 `GET /api/v1/projects/{project}/ota?current_build=1002003`，携带 `Authorization: Bearer <Client Key>`。有更高在架构建时返回原始固件和 `Content-Length`、`X-MD5`、`X-SHA256`、`X-Release-Tag`、`X-Release-Build`；没有更高版本、项目归档或全部版本下架时返回 304。缺少或无效的构建号返回 400，凭据无效返回 401。构建号按 `主版本 × 1000000 + 次版本 × 1000 + 补丁版本` 计算，每段为 0–999。

这个接口也可供 ESP-IDF `esp_https_ota` 使用。设备自行提供联网方式，H2、P4 等芯片需要外部联网能力。直连 OTA 通过 HTTPS 认证服务器，摘要用于检查文件完整性；需要验证 RD 的 Ed25519 签名时，先获取 `latest`，验证 Base64 解码后的清单原始字节及其项目、目标、构建号，再按清单构建号下载并校验大小和 SHA-256。需要多次请求分段下载时，也应使用固定构建号的下载接口，避免跨版本读取。

现有 CI 上传 Action 可直接发布 ESP32 固件：把 `artifact` 指向应用 `.bin`，无需传 `build`。项目设置中提供可复制的设备请求模板。

## 设备备份与恢复

在项目的 **设备备份 → 备份设置** 或 **项目设置 → 设备备份** 中开启功能。新项目和升级前已有的项目默认关闭。设备需要主动调用备份接口，日常配置变化、更新检查和 OTA 不会触发备份。

- 每台设备单独签发一个 Client Key。设备只能读写该项目中原 Key 对应的备份。共用 Key 的设备会共用历史。Key 遗失或撤销后，新 Key 无法取回原备份。CI 上传密钥没有备份权限。
- 单份默认上限为 **1 MiB**（可设 1–16 MiB），独立于产物大小限制。每台设备默认保留 **10 份**（可设 1–20 份）。默认跳过与最近一份内容相同的上传，保留原来的时间和备注。
- 默认在新增备份成功时清理该设备超出上限的最早记录。调低保留数量不会立即删除文件。关闭自动清理后，达到上限时拒绝新增备份。
- 管理员可在 **设备备份** 筛选设备，或从 **客户端** 进入历史，查看详情、下载和确认删除。关闭功能、归档项目、撤销或隐藏凭据均保留已有备份。**操作记录** 可查上传、去重、下载、删除、自动清理和设置修改。下载记录只表示服务提供了文件，实际恢复由设备执行。

服务将原始文件通过 AES-GCM 加密存入 SQLite，认证数据绑定项目、设备凭据 ID 和备份 ID。文件名、版本、备注、大小和 SHA-256 等元数据以明文存储。请从备份及元数据中排除 Client Key 和其他密钥，尤其是 `calendar.conf` 中的 `update_client_key`。管理员可以下载解密后的文件。

### 设备接口

以下路径均相对于 `/api/v1/projects/{project}`，每次请求都要携带 `Authorization: Bearer <Client Key>`。

| 方法和路径 | 结果 |
| --- | --- |
| `POST /backups` | 请求体为一个非空文件的原始字节。新增返回 201 和元数据，重复内容沿用最近记录时返回 200 和 `duplicate: true`。 |
| `GET /backups` | `items` 按保存顺序从新到旧列出本机备份，无记录时为空数组。 |
| `GET /backups/latest` | 最近一份备份的元数据。 |
| `GET /backups/latest/download` | 下载最近一份文件。 |
| `GET /backups/{id}/download` | 下载指定历史文件。 |

支持 JSON、INI、YAML、ZIP、二进制和自定义格式。服务不解析或解压文件。可用 `Content-Type` 指定文件类型，默认 `application/octet-stream`。直接发送文件，不使用 multipart、Base64 包装或 `Content-Encoding`。可选的 `X-Backup-Filename`（不带路径，最多 255 字节）、`X-Software-Version`、`X-Config-Version`（各 80 个字符）、`X-Backup-Note`（240 个字符）使用 UTF-8 百分号编码。可传 `X-SHA256` 供服务校验原始字节。

元数据包含 `id`、`created`（Unix 秒）、`filename`、`contentType`、`size`（字节）、`sha256`（十六进制）、`softwareVersion`、`configVersion` 和 `note`。下载返回原始字节及 `X-Backup-ID`、`X-SHA256` 和 `Content-Length`。恢复时建议先选定记录，再按 ID 下载。设备应先校验大小、SHA-256 和配置兼容性，再替换本地文件，并保留本机凭据。

无效文件或摘要返回 400，凭据无效返回 401，未启用返回 403，备份不存在或没有最新记录返回 404。项目归档或保留数量已满返回 409，超出大小限制返回 413，传输格式错误返回 415。并发传输繁忙时返回 429，请按 `Retry-After` 重试。

### 运行设备端示例

使用 Node.js 22 或更新版本。为设备设置环境变量 `UPDATE_ORIGIN`、`UPDATE_PROJECT` 和 `UPDATE_CLIENT_KEY`，再从仓库根目录运行[示例脚本](examples/device-backup.mjs)。

```sh
node examples/device-backup.mjs upload settings.json
node examples/device-backup.mjs list
node examples/device-backup.mjs restore latest restored.json
```

将 `latest` 换成历史记录的 `id` 即可恢复指定版本。默认只写入新文件。确认可替换目标时，追加 `--replace`，示例会先写入同目录临时文件再重命名。可设置 `SOFTWARE_VERSION`、`CONFIG_VERSION`、`BACKUP_NOTE` 和 `BACKUP_CONTENT_TYPE`。设置了 `CONFIG_VERSION` 时，示例拒绝恢复版本不匹配的文件。接入实际设备时还应按应用规则校验配置内容。

## 接口

设备使用 `Authorization: Bearer <Client Key>`。

- `GET /api/v1/projects/{project}/latest` 返回 Base64 编码的签名清单和 Ed25519 签名。项目没有在架版本时返回 204。
- `GET /api/v1/projects/{project}/releases/{build}/artifact` 下载指定在架构建的产物。
- `GET /api/v1/projects/{project}/ota?current_build={build}` 为 ESP32 下载更高构建的应用固件，无更新返回 304。支持 HEAD 和 Range；多次分段下载应使用固定构建号的产物接口。

CI 平台使用 `Authorization: Bearer <API Key>` 和 `Content-Type: application/octet-stream`，向 `POST /api/v1/projects/{project}/releases/{tag}` 上传产物并发布。Android 请求另传 `X-Release-Build`。可用 `X-Artifact-Filename` 提供百分号编码的 UTF-8 文件名。Owl Assistant 的两个工作流使用本项目的发布 Action。

后台下架接口为 `POST /api/admin/projects/{project}/releases/{tag}/withdraw`，需要管理员会话及同源 `Origin`。重复请求返回同一条下架记录。

## 项目结构

- `cmd/release-dispatcher` 放置服务入口、部署配置和启动流程。
- `internal/httpapi` 放置路由、认证、项目与版本接口及产物校验。
- `internal/store` 放置 GORM 模型、查询和事务。
- `web` 放置 Vue 管理后台。

本地构建服务可在本目录运行 `go build ./cmd/release-dispatcher`。

## 许可证

本项目采用 The Unlicense。软件按现状提供，明示或默示担保及作者责任的排除条款见 [LICENSE](LICENSE)。
