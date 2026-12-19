<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { message } from 'ant-design-vue'
import { services, type systemv1_Content } from '../../services'
import { useAuthStore } from '../../stores/auth'
import PageHeader from '../../components/PageHeader.vue'
import { uploadMultipart } from '../../services/request'
import { formatJson, formatTime } from '../../utils/format'
import { CONTENT_KEYS } from '../../utils/labels'

const auth = useAuthStore()
const activeKey = ref('points_rules_desc')
const loading = ref(false)
const saving = ref(false)
const content = ref<systemv1_Content | undefined>()
const rawValue = ref('')
const uploading = ref(false)

async function load() {
  loading.value = true
  try {
    content.value = await services.system.GetContent({ key: activeKey.value })
    rawValue.value = formatJson(content.value.value || '{}')
  } finally {
    loading.value = false
  }
}

onMounted(load)

function switchKey(key: string) {
  activeKey.value = key
  content.value = undefined
  load()
}

async function save() {
  let parsed: unknown
  try {
    parsed = JSON.parse(rawValue.value)
  } catch {
    message.warning('内容必须是合法 JSON')
    return
  }
  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
    message.warning('内容必须是 JSON 对象')
    return
  }
  saving.value = true
  try {
    content.value = await services.system.UpdateContent({
      key: activeKey.value,
      value: JSON.stringify(parsed),
    })
    rawValue.value = formatJson(content.value.value || '{}')
    message.success('内容已保存')
  } finally {
    saving.value = false
  }
}

function format() {
  rawValue.value = formatJson(rawValue.value)
}

function onImageChange(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  if (file) uploadImage(file)
  input.value = ''
}

async function uploadImage(file: File) {
  uploading.value = true
  try {
    const form = new FormData()
    form.append('file', file)
    content.value = await uploadMultipart<systemv1_Content>(`v1/contents/${activeKey.value}/image`, form)
    rawValue.value = formatJson(content.value.value || '{}')
    message.success('图片已上传并更新 image_url')
  } finally {
    uploading.value = false
  }
}
</script>

<template>
  <div>
    <PageHeader title="内容管理" subtitle="维护小程序端展示的内容配置（JSON 对象）。">
      <template #extra>
        <a-button v-if="auth.isAdmin" :loading="saving" type="primary" @click="save">保存</a-button>
      </template>
    </PageHeader>

    <div class="table-card">
      <a-card :bordered="false">
        <a-space direction="vertical" style="width: 100%" size="middle">
          <a-radio-group v-model:value="activeKey" button-style="solid" @change="switchKey(activeKey)">
            <a-radio-button v-for="item in CONTENT_KEYS" :key="item.key" :value="item.key">{{ item.label }}</a-radio-button>
          </a-radio-group>

          <a-spin :spinning="loading">
            <div class="filter-bar" style="margin-bottom: 8px">
              <span class="muted">key：{{ activeKey }}</span>
              <span class="muted">最近更新：{{ formatTime(content?.updatedAt) }}</span>
              <a-button v-if="auth.isAdmin" size="small" @click="format">格式化 JSON</a-button>
              <template v-if="auth.isAdmin && activeKey === 'official_account'">
                <label class="upload-btn" :class="{ disabled: uploading }">
                  {{ uploading ? '上传中...' : '上传公众号二维码图片' }}
                  <input type="file" accept="image/png,image/jpeg" :disabled="uploading" @change="onImageChange" />
                </label>
              </template>
            </div>
            <a-textarea
              v-model:value="rawValue"
              :rows="16"
              class="mono"
              :disabled="!auth.isAdmin"
              placeholder='例如：{"text":"..."}'
            />
          </a-spin>
        </a-space>
      </a-card>
    </div>
  </div>
</template>

<style scoped>
.upload-btn {
  display: inline-flex;
  align-items: center;
  height: 24px;
  padding: 0 8px;
  border: 1px solid #d9d9d9;
  border-radius: 4px;
  background: #fff;
  cursor: pointer;
  font-size: 14px;
}
.upload-btn.disabled { opacity: 0.6; cursor: not-allowed; }
.upload-btn input { display: none; }
</style>
