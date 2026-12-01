<script setup lang="ts">
import { ref, watch } from 'vue'
import { t } from '../i18n'
import { date } from '../format'
import { checkLabels, platforms, targetIDs, targetLabel, targets, type ProjectFilters, type ProjectOverview } from './types'

const props = defineProps<{
  projects: ProjectOverview[]
  filters: ProjectFilters
  link: (slug: string, tag?: string) => string
}>()
const emit = defineEmits<{
  filter: [value: ProjectFilters]
  create: []
}>()
const search = ref(props.filters.q)
watch(() => props.filters.q, value => search.value = value)

function apply(target = props.filters.target, status = props.filters.status) {
  emit('filter', { q: search.value.trim(), target, status })
}

function clear() {
  search.value = ''
  apply('')
}
</script>

<template>
  <div class="project-header overview-header">
    <div><h1>{{ t('项目总览') }}</h1><p class="muted">{{ t('查看设备正在接收的版本，继续处理待发布草稿。') }}</p></div>
    <button class="primary" @click="emit('create')"><span class="button-plus" aria-hidden="true">+</span> {{ t('新建项目') }}</button>
  </div>

  <section class="panel project-directory" :aria-label="t('项目列表')">
    <form class="directory-toolbar" role="search" :aria-label="t('搜索项目')" @submit.prevent="apply()">
      <label class="directory-search">
        <span class="sr-only">{{ t('项目名称或标识') }}</span>
        <span class="search-icon" aria-hidden="true"></span>
        <input v-model="search" type="search" maxlength="80" :placeholder="t('搜索项目名称或标识')">
      </label>
      <label class="platform-filter">
        <span class="sr-only">{{ t('按平台筛选') }}</span>
        <select :value="filters.target" @change="apply(($event.target as HTMLSelectElement).value)">
          <option value="">{{ t('全部平台') }}</option>
          <option v-for="target in targetIDs" :key="target" :value="target">{{ targetLabel(target) }}</option>
        </select>
      </label>
      <label class="platform-filter">
        <span class="sr-only">{{ t('按项目状态筛选') }}</span>
        <select :value="filters.status" @change="apply(filters.target, ($event.target as HTMLSelectElement).value)">
          <option value="">{{ t('使用中') }}</option>
          <option value="archived">{{ t('已归档') }}</option>
        </select>
      </label>
      <button class="outline">{{ t('搜索') }}</button>
      <button v-if="filters.q || filters.target" type="button" class="quiet clear-project-filter" @click="clear">{{ t('清除筛选') }}</button>
    </form>

    <div v-if="!projects.length" class="directory-empty">
      <h2>{{ filters.q || filters.target ? t('没有匹配的项目') : filters.status ? t('没有归档项目') : t('还没有项目') }}</h2>
      <p v-if="filters.q || filters.target" class="muted">{{ t('换个关键词或清除筛选。') }}</p>
      <button v-if="filters.q || filters.target" class="outline" @click="clear">{{ t('清除筛选') }}</button>
      <button v-else-if="filters.status" class="outline" @click="apply('', '')">{{ t('查看使用中的项目') }}</button>
      <button v-else class="primary" @click="emit('create')">{{ t('新建项目') }}</button>
    </div>

    <template v-else>
      <div class="directory-row directory-head" aria-hidden="true">
        <span>{{ t('项目') }}</span><span>{{ t('当前推送') }}</span><span>{{ t('最新草稿') }}</span><span>{{ t('签名状态') }}</span><span></span>
      </div>
      <article v-for="project in projects" :key="project.slug" class="directory-row project-entry" :aria-label="project.name">
        <div class="project-identity">
          <span class="platform-icon" :class="targets[project.target].platform" aria-hidden="true">{{ platforms[targets[project.target].platform].icon }}</span>
          <div>
            <h2><a :href="link(project.slug)">{{ project.name }}</a></h2>
            <p class="project-caption"><code>{{ project.slug }}</code><span>{{ targetLabel(project.target) }}</span></p>
          </div>
        </div>

        <div class="directory-cell directory-current">
          <p class="directory-field">{{ t('当前推送') }}</p>
          <div class="directory-version">
            <a v-if="project.current" class="tag-link" :href="link(project.slug, project.current.tag)">{{ project.current.tag }}</a>
            <span v-else class="muted">{{ project.archivedAt ? t('已暂停分发') : t('无可用版本') }}</span>
            <span v-if="project.current" class="muted">{{ t('构建 {build}', { build: project.current.build }) }}</span>
          </div>
          <p v-if="project.lastPublished" class="muted directory-subtitle directory-published"><span>{{ t('最近发布') }}</span> <time>{{ date(project.lastPublished) }}</time></p>
          <p class="muted directory-subtitle">{{ t('{available} 在架 · {withdrawn} 已下架', { available: project.available, withdrawn: project.withdrawn }) }}</p>
        </div>

        <div class="directory-cell directory-draft">
          <p class="directory-field">{{ t('最新草稿') }}</p>
          <div v-if="project.latestDraft" class="directory-version">
            <a class="tag-link" :href="link(project.slug, project.latestDraft.tag)">{{ project.latestDraft.tag }}</a>
            <span class="status" :class="project.draftCheck === 'verified' ? 'good' : project.draftCheck === 'skipped' ? 'closed' : 'pending'">
              {{ project.draftCheck ? t(checkLabels[project.draftCheck]) : t('待处理') }}
            </span>
          </div>
          <span v-else class="muted">{{ t('无草稿') }}</span>
          <p v-if="project.drafts > 1" class="muted directory-subtitle">{{ t('共 {count} 个草稿', { count: project.drafts }) }}</p>
        </div>

        <div class="directory-signing">
          <p class="directory-field">{{ t('签名状态') }}</p>
          <span class="signing-state" :class="project.signing ? 'good' : project.signingRevokedAt ? 'closed' : 'pending'">
            {{ project.signing ? t('已就绪') : project.signingRevokedAt ? t('已撤销') : t('缺少密钥') }}
          </span>
        </div>
        <a class="directory-open" :href="link(project.slug)" :aria-label="t('打开 {name}', { name: project.name })" :title="t('打开项目')"><span aria-hidden="true">→</span></a>
      </article>
    </template>
  </section>
</template>
