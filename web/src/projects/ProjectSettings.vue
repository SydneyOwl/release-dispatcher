<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { APIError } from '../api'
import { t } from '../i18n'
import type { Limits } from '../settings'
import GitHubSettings from './GitHubSettings.vue'
import { platforms, targetLabel, targets, updateVariablePrefix, type ProjectAction, type ProjectOverview } from './types'

const props = defineProps<{ project: ProjectOverview; publicKey?: string; limits?: Limits }>()
const emit = defineEmits<{ edit: []; clients: []; backups: []; backupSettings: []; upload: []; signing: []; lifecycle: [action: ProjectAction]; loginRequired: [error: APIError] }>()
const canArchive = computed(() => props.project.lastPublished !== null || props.project.hasBackups)
const android = computed(() => targets[props.project.target].platform === 'android')
const esp32 = computed(() => targets[props.project.target].platform === 'esp32')
const builtin = computed(() => platforms[targets[props.project.target].platform].builtin)
const kindle = computed(() => props.project.target === 'kindle-voyage')
const androidUpdater = computed(() => props.project.target === 'android-arm64')
const prefix = computed(() => updateVariablePrefix(props.project.target))
const origin = window.location.origin
const copied = ref('')
const copyError = ref('')
const scriptPath = computed(() => `/projects/${props.project.slug}/artifact-script`)
const variables = computed(() => [
  { name: 'UPDATE_ORIGIN', value: origin },
  { name: `${prefix.value}_UPDATE_PROJECT`, value: props.project.slug },
  { name: `${prefix.value}_UPDATE_PUBLIC_KEY`, value: props.publicKey },
])
const variablesText = computed(() => variables.value.filter(item => item.value).map(item => `${item.name}=${item.value}`).join('\n'))
const secretName = computed(() => `${prefix.value}_UPDATE_UPLOAD_KEY`)
const device = computed(() => `update_url=${origin}\nupdate_project=${props.project.slug}\nupdate_client_key=<${t('此设备的 Client Key')}>`)
const ota = computed(() => `GET ${origin}/api/v1/projects/${props.project.slug}/ota?current_build=<${t('设备当前构建号')}>\nAuthorization: Bearer <${t('此设备的 Client Key')}>`)
watch(() => props.project.slug, () => { copied.value = ''; copyError.value = '' })

async function copy(value: string, item: string) {
  copyError.value = ''
  try {
    await navigator.clipboard.writeText(value)
    copied.value = item
  } catch {
    copied.value = ''
    copyError.value = '无法访问剪贴板，可以选中文字手动复制。'
  }
}
</script>

<template>
  <section class="settings-layout">
    <div class="settings-column">
      <section class="panel settings-panel">
        <div class="content-heading">
          <div><h2>{{ t('项目和校验') }}</h2><p class="muted">{{ t('构建目标和发布前的产物检查。') }}</p></div>
          <button class="outline" @click="emit('edit')">{{ t('编辑设置') }}</button>
        </div>
        <dl class="setting-facts">
          <div><dt>{{ t('项目名称') }}</dt><dd>{{ project.name }}</dd></div>
          <div><dt>{{ t('项目标识') }}</dt><dd><code>{{ project.slug }}</code></dd></div>
          <div><dt>{{ t('构建目标') }}</dt><dd>{{ targetLabel(project.target) }}</dd></div>
          <div v-if="builtin"><dt>{{ t('内置产物校验') }}</dt><dd><span class="status" :class="project.verifyArtifacts ? 'good' : 'closed'">{{ project.verifyArtifacts ? t('已开启') : t('已关闭') }}</span></dd></div>
          <template v-if="android && (project.verifyArtifacts || project.apkPackage || project.apkCertificate)">
            <div><dt>{{ t('Android 包名') }}</dt><dd>{{ project.apkPackage || t('未配置') }}</dd></div>
            <div><dt>{{ t('APK 证书指纹') }}</dt><dd><code>{{ project.apkCertificate || t('未配置') }}</code></dd></div>
          </template>
        </dl>
        <div class="project-script-field">
          <div class="content-heading">
            <div class="actions">
              <h3>{{ t('Lua 校验脚本') }}</h3>
              <span class="status" :class="project.artifactScriptSHA256 ? 'good' : 'closed'">{{ project.artifactScriptSHA256 ? t('已配置') : t('未配置') }}</span>
            </div>
            <a v-if="project.artifactScriptSHA256" class="outline action-link" :href="'/api/admin' + scriptPath" download>{{ t('下载脚本') }}</a>
          </div>
          <dl v-if="project.artifactScriptSHA256">
            <dt>{{ t('脚本 SHA-256') }}</dt><dd><code>{{ project.artifactScriptSHA256 }}</code></dd>
          </dl>
          <p class="muted">{{ t('脚本返回 true 时通过，返回 false 时可附上原因。') }} <template v-if="limits">{{ t('文件上限 {size} KiB。', { size: limits.scriptSourceKiB }) }}</template></p>
          <details>
            <summary>{{ t('脚本示例') }}</summary>
            <pre class="config-inline"><code>if artifact.size &gt; 20 * 1024 * 1024 then
  return false, "{{ t('产物大于 20 MiB') }}"
end
return true</code></pre>
            <p class="muted">{{ t('可读取产物名称、版本和 SHA-256，也可用') }} <code>artifact.read</code>{{ t('、') }}<code>artifact.zip_has</code>{{ t('、') }}<code>artifact.zip_read</code> {{ t('检查文件内容。') }}</p>
          </details>
        </div>
      </section>
      <section class="panel settings-panel device-panel">
        <div class="content-heading">
          <div>
            <h2>{{ t('设备配置') }}</h2>
            <p v-if="androidUpdater" class="muted">{{ t('Android 启动页 → 凭据设置') }}</p>
            <p v-else-if="kindle" class="muted">{{ t(platforms.kindle.otaHint) }}</p>
          </div>
        </div>
        <p v-if="androidUpdater" class="device-instruction">{{ t('点启动页齿轮，填入为该设备创建的更新 Client Key。进入应用后，在设置中检查更新。') }}</p>
        <pre v-else-if="kindle" class="config-inline"><code>{{ device }}</code></pre>
        <template v-else-if="esp32">
          <p class="device-instruction">{{ t('使用 Arduino HTTPUpdate 或 ESP-IDF esp_https_ota，通过 HTTPS 拉取应用固件。设备须配置 OTA 分区。') }}</p>
          <pre class="config-inline"><code>{{ ota }}</code></pre>
          <p class="muted">{{ t('构建号 = 主版本 × 1000000 + 次版本 × 1000 + 补丁版本；无更高版本时返回 304。') }}</p>
          <p class="muted">{{ t('直连 OTA 使用 HTTPS 认证服务器；需要验证 Ed25519 清单的客户端可使用 latest 接口。') }}</p>
        </template>
        <p v-else class="device-instruction">{{ t('兼容的客户端可以用项目的 Client Key 检查更新和下载产物。也可以从版本发布页手动下载。') }}</p>
        <div class="actions settings-actions">
          <button class="text-button" @click="emit('clients')">{{ t('管理设备凭据') }} <span aria-hidden="true">→</span></button>
          <button v-if="kindle" type="button" class="outline" @click="copy(device, 'device')">{{ copied === 'device' ? t('已复制') : t('复制模板') }}</button>
          <button v-if="esp32" type="button" class="outline" @click="copy(ota, 'device')">{{ copied === 'device' ? t('已复制') : t('复制模板') }}</button>
        </div>
      </section>
      <section class="panel settings-panel">
        <div class="content-heading">
          <div>
            <div class="actions">
              <h2>{{ t('设备备份') }}</h2>
              <span class="status" :class="project.backups.enabled ? 'good' : 'closed'">{{ t(project.backups.enabled ? '已开启' : '已关闭') }}</span>
            </div>
            <p class="muted">{{ t('仅保存设备主动上传的备份，恢复由持有原 Client Key 的设备发起。') }}</p>
          </div>
        </div>
        <dl class="setting-facts">
          <div><dt>{{ t('单份大小上限') }}</dt><dd>{{ project.backups.limitMiB }} MiB</dd></div>
          <div><dt>{{ t('每台设备保留数量') }}</dt><dd>{{ t('{count} 份', { count: project.backups.keep }) }}</dd></div>
          <div><dt>{{ t('跳过重复备份') }}</dt><dd>{{ t(project.backups.dedupe ? '已开启' : '已关闭') }}</dd></div>
          <div><dt>{{ t('自动清理旧备份') }}</dt><dd>{{ t(project.backups.autoClean ? '已开启' : '已关闭') }}</dd></div>
        </dl>
        <div class="actions settings-actions">
          <button class="text-button" @click="emit('backups')">{{ t('查看设备备份') }} <span aria-hidden="true">→</span></button>
          <button class="outline" @click="emit('backupSettings')">{{ t('备份设置') }}</button>
        </div>
      </section>
      <section class="panel settings-panel">
        <div class="content-heading">
          <div>
            <h2>{{ t('项目管理') }}</h2>
            <p v-if="project.archivedAt" class="muted">{{ t('已归档。恢复后可继续发布和分发。') }}</p>
            <p v-else-if="canArchive" class="muted">{{ t('归档会暂停发布、分发和设备备份，保留历史记录。') }}</p>
            <p v-else class="muted">{{ t('此项目从未发布，可以永久删除。') }}</p>
          </div>
          <button v-if="project.archivedAt" class="outline" @click="emit('lifecycle', 'restoreProject')">{{ t('恢复项目') }}</button>
          <button v-else-if="canArchive" class="outline" @click="emit('lifecycle', 'archiveProject')">{{ t('归档项目') }}</button>
          <button v-else class="outline text-danger" @click="emit('lifecycle', 'deleteProject')">{{ t('删除项目') }}</button>
        </div>
      </section>
    </div>

    <div class="settings-column">
      <GitHubSettings :key="project.slug" :slug="project.slug" @login-required="emit('loginRequired', $event)" />
      <section class="panel settings-panel actions-config">
        <div class="content-heading"><div><h2>{{ t('Actions 上传配置') }}</h2><p class="muted">{{ t('在仓库的 Actions 设置中添加以下配置。') }}</p></div></div>
        <div class="config-group">
          <div class="config-group-head">
            <h3>Variables</h3>
            <button type="button" class="outline" @click="copy(variablesText, 'variables')">{{ copied === 'variables' ? t('已复制') : t('复制全部变量') }}</button>
          </div>
          <dl class="config-list">
            <div v-for="item in variables" :key="item.name" class="config-row">
              <div><dt><code>{{ item.name }}</code></dt><dd><code v-if="item.value">{{ item.value }}</code><span v-else class="muted">{{ t('等待生成签名公钥') }}</span></dd></div>
              <button v-if="item.value" type="button" class="quiet config-copy" :aria-label="t('复制 {name} 的值', { name: item.name })" @click="copy(item.value, item.name)">{{ copied === item.name ? t('已复制') : t('复制值') }}</button>
              <button v-else type="button" class="quiet config-copy" @click="emit('signing')">{{ t('签名设置') }} <span aria-hidden="true">→</span></button>
            </div>
          </dl>
        </div>
        <div class="config-group">
          <div class="config-group-head"><h3>{{ t('Secret 名称') }}</h3></div>
          <div class="config-row config-secret">
            <code>{{ secretName }}</code>
            <button type="button" class="quiet config-copy" @click="copy(secretName, 'secret')">{{ copied === 'secret' ? t('已复制') : t('复制名称') }}</button>
          </div>
          <button class="text-button" @click="emit('upload')">{{ t('管理上传凭据') }} <span aria-hidden="true">→</span></button>
        </div>
        <p v-if="copyError" class="error" role="alert">{{ t(copyError) }}</p>
      </section>
    </div>
  </section>
</template>
