<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { Modal, message } from 'ant-design-vue'
import { PlusOutlined, SearchOutlined } from '@ant-design/icons-vue'
import dayjs, { type Dayjs } from 'dayjs'
import { services, type publiclinkv1_PublicLink } from '../../services'
import { useAuthStore } from '../../stores/auth'
import { usePagedList } from '../../composables/usePagedList'
import PageHeader from '../../components/PageHeader.vue'
import SimplePager from '../../components/SimplePager.vue'
import { copyText, h5Url } from '../../utils/clipboard'
import { uploadMultipart } from '../../services/request'
import { formatTime } from '../../utils/format'
import { celEq, joinFilter } from '../../utils/filter'
import {
  PUBLIC_LINK_AUTH_LABELS,
  PUBLIC_LINK_KIND_COLORS,
  PUBLIC_LINK_KIND_LABELS,
  PUBLIC_LINK_STATUS_LABELS,
  colorOf,
  labelOf,
  toOptions,
} from '../../utils/labels'

const DEFAULT_SHARE_IMAGE = '/static/publiclink/default-share.png'
const auth = useAuthStore()
const kind = ref<string | undefined>()
const status = ref<string | undefined>()
const tokenKeyword = ref('')

const { rows, loading, pageIndex, hasPrev, hasNext, reload, load, next, prev } = usePagedList<publiclinkv1_PublicLink>(
  async (pageToken) => {
    const res = await services.publicLink.ListPublicLinks({
      pageSize: 20,
      pageToken,
      filter: joinFilter([
        celEq('kind', kind.value),
        celEq('status', status.value),
        tokenKeyword.value.trim() ? celEq('token', tokenKeyword.value.trim()) : '',
      ]),
      orderBy: 'created_at desc',
    })
    return { rows: res.publicLinks ?? [], nextPageToken: res.nextPageToken }
  },
)

onMounted(load)

const columns = [
  { title: '标题', dataIndex: 'title', key: 'title', width: 220 },
  { title: '分享图', key: 'shareImage', width: 80 },
  { title: '类型', dataIndex: 'kind', key: 'kind', width: 100 },
  { title: '授权策略', dataIndex: 'authPolicy', key: 'authPolicy', width: 140 },
  { title: '状态', dataIndex: 'status', key: 'status', width: 90 },
  { title: '访问链接', key: 'url', width: 260 },
  { title: '有效期', key: 'validity', width: 240 },
  { title: '更新时间', dataIndex: 'updatedAt', key: 'updatedAt', width: 160 },
  { title: '操作', key: 'action', width: 260 },
]

async function copyLink(record: publiclinkv1_PublicLink) {
  const url = h5Url(record.kind, record.token)
  if (!url) return
  const ok = await copyText(url)
  if (ok) message.success('访问链接已复制')
  else message.warning('复制失败，请手动复制')
}

const modalOpen = ref(false)
const editing = ref<publiclinkv1_PublicLink | undefined>()
const uploadingShareImage = ref(false)
const form = reactive({
  kind: 'lottery',
  title: '',
  startAt: undefined as Dayjs | undefined,
  endAt: undefined as Dayjs | undefined,
  shareDesc: '',
  shareImage: '',
  config: '',
})

const authPolicyHint = () => (form.kind === 'lottery' ? '微信网页授权（自动）' : '免登录（自动）')

function openCreate() {
  editing.value = undefined
  form.kind = 'lottery'
  form.title = ''
  form.startAt = undefined
  form.endAt = undefined
  form.shareDesc = ''
  form.shareImage = ''
  form.config = ''
  modalOpen.value = true
}

function openEdit(record: publiclinkv1_PublicLink) {
  editing.value = record
  form.kind = record.kind || 'lottery'
  form.title = record.title || ''
  form.startAt = record.startAt ? dayjs(record.startAt) : undefined
  form.endAt = record.endAt ? dayjs(record.endAt) : undefined
  form.shareDesc = record.shareDesc || ''
  form.shareImage = record.shareImage || ''
  form.config = record.config || ''
  modalOpen.value = true
}

function iso(v?: Dayjs) {
  return v ? v.format('YYYY-MM-DDTHH:mm:ssZ') : undefined
}

function onShareImageChange(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (file) void uploadShareImage(file)
}

async function uploadShareImage(file: File) {
  if (!file.type.startsWith('image/')) {
    message.warning('请选择图片文件')
    return
  }
  uploadingShareImage.value = true
  try {
    const body = new FormData()
    body.append('file', file)
    const result = await uploadMultipart<{ url?: string }>('v1/public-links/share-image', body)
    if (!result.url) throw new Error('上传接口未返回图片地址')
    form.shareImage = result.url
    message.success('分享图已上传')
  } finally {
    uploadingShareImage.value = false
  }
}

function validateConfig(raw: string) {
  const text = raw.trim()
  if (!text) return { ok: true, value: undefined as string | undefined }
  try {
    JSON.parse(text)
    return { ok: true, value: text }
  } catch {
    message.warning('config 不是合法 JSON')
    return { ok: false, value: undefined }
  }
}

async function submit() {
  const cfg = validateConfig(form.config)
  if (!cfg.ok) return
  if (editing.value?.id) {
    await services.publicLink.UpdatePublicLink({
      id: editing.value.id,
      title: form.title.trim(),
      startAt: iso(form.startAt),
      endAt: iso(form.endAt),
      shareDesc: form.shareDesc.trim(),
      shareImage: form.shareImage.trim(),
      config: cfg.value,
    })
    message.success('更新成功')
  } else {
    await services.publicLink.CreatePublicLink({
      kind: form.kind,
      title: form.title.trim(),
      authPolicy: undefined,
      startAt: iso(form.startAt),
      endAt: iso(form.endAt),
      shareDesc: form.shareDesc.trim(),
      shareImage: form.shareImage.trim(),
      config: cfg.value,
    })
    message.success('创建成功')
  }
  modalOpen.value = false
  await load()
}

async function toggle(record: publiclinkv1_PublicLink) {
  if (!record.id) return
  if (record.status === 'active') {
    await services.publicLink.DisablePublicLink({ id: record.id })
    message.success('链接已停用')
  } else {
    await services.publicLink.EnablePublicLink({ id: record.id })
    message.success('链接已启用')
  }
  await load()
}

function confirmToggle(record: publiclinkv1_PublicLink) {
  const disabling = record.status === 'active'
  Modal.confirm({
    title: disabling ? '停用链接' : '启用链接',
    content: disabling
      ? '停用后该 H5 链接立即无法访问，是否继续？'
      : '启用后该 H5 链接恢复访问，是否继续？',
    okText: '确认',
    cancelText: '取消',
    okButtonProps: { danger: disabling },
    onOk: () => toggle(record),
  })
}

function regenerate(record: publiclinkv1_PublicLink) {
  if (!record.id) return
  Modal.confirm({
    title: '重新生成 token',
    content: '重新生成后旧链接立即失效，是否继续？',
    okText: '重新生成',
    cancelText: '取消',
    okButtonProps: { danger: true },
    onOk: async () => {
      await services.publicLink.RegeneratePublicLinkToken({ id: record.id as string })
      message.success('token 已重新生成')
      await load()
    },
  })
}
</script>

<template>
  <div>
    <PageHeader title="公开链接" subtitle="管理免登录 H5 入口链接（抽签 / 音频核对），可停用、启用或重新生成 token。">
      <template #extra>
        <a-button v-if="auth.isAdmin" type="primary" @click="openCreate">
          <template #icon><PlusOutlined /></template>
          新建链接
        </a-button>
      </template>
    </PageHeader>

    <div class="table-card">
      <a-card :bordered="false">
        <div class="filter-bar">
          <a-select v-model:value="kind" allow-clear placeholder="类型" style="width: 130px" :options="toOptions(PUBLIC_LINK_KIND_LABELS)" />
          <a-select v-model:value="status" allow-clear placeholder="状态" style="width: 110px" :options="toOptions(PUBLIC_LINK_STATUS_LABELS)" />
          <a-input v-model:value="tokenKeyword" allow-clear placeholder="token（精确）" style="width: 240px" @press-enter="reload">
            <template #prefix><SearchOutlined /></template>
          </a-input>
          <a-button type="primary" :loading="loading" @click="reload">查询</a-button>
        </div>

        <a-table
          :columns="columns"
          :data-source="rows"
          :loading="loading"
          :pagination="false"
          :scroll="{ x: 1550 }"
          row-key="id"
          class="link-table"
        >
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'title'">
              <!-- 标题过长时省略，悬停通过 title 展示完整内容 -->
              <div class="cell-ellipsis" :title="record.title || '-'">{{ record.title || '-' }}</div>
            </template>
            <template v-else-if="column.key === 'shareImage'">
              <img
                class="share-thumb"
                :src="record.shareImage || DEFAULT_SHARE_IMAGE"
                :alt="record.title || '分享图'"
              />
            </template>
            <template v-else-if="column.key === 'kind'">
              <a-tag :color="colorOf(PUBLIC_LINK_KIND_COLORS, record.kind)">{{ labelOf(PUBLIC_LINK_KIND_LABELS, record.kind) }}</a-tag>
            </template>
            <template v-else-if="column.key === 'authPolicy'">
              <span class="cell-nowrap">{{ labelOf(PUBLIC_LINK_AUTH_LABELS, record.authPolicy) }}</span>
            </template>
            <template v-else-if="column.key === 'status'">
              <a-tag :color="record.status === 'active' ? 'success' : 'default'">{{ labelOf(PUBLIC_LINK_STATUS_LABELS, record.status) }}</a-tag>
            </template>
            <template v-else-if="column.key === 'url'">
              <div class="mono cell-ellipsis" :title="h5Url(record.kind, record.token)">{{ h5Url(record.kind, record.token) }}</div>
            </template>
            <template v-else-if="column.key === 'validity'">
              <span
                class="muted cell-nowrap"
                :title="`${formatTime(record.startAt)} ~ ${formatTime(record.endAt)}`"
              >{{ formatTime(record.startAt) }} ~ {{ formatTime(record.endAt) }}</span>
            </template>
            <template v-else-if="column.key === 'updatedAt'">
              <span class="cell-nowrap">{{ formatTime(record.updatedAt) }}</span>
            </template>
            <template v-else-if="column.key === 'action'">
              <a-space :size="4" wrap>
                <a-button type="link" size="small" style="padding: 0 4px" @click="copyLink(record)">复制链接</a-button>
                <template v-if="auth.isAdmin">
                  <a-button type="link" size="small" style="padding: 0 4px" @click="openEdit(record)">编辑</a-button>
                  <a-button
                    type="link"
                    size="small"
                    style="padding: 0 4px"
                    :danger="record.status === 'active'"
                    @click="confirmToggle(record)"
                  >
                    {{ record.status === 'active' ? '停用' : '启用' }}
                  </a-button>
                  <a-button type="link" size="small" style="padding: 0 4px" danger @click="regenerate(record)">重置 token</a-button>
                </template>
              </a-space>
            </template>
          </template>
        </a-table>
        <SimplePager :page-index="pageIndex" :has-prev="hasPrev" :has-next="hasNext" :loading="loading" @prev="prev" @next="next" />
      </a-card>
    </div>

    <a-modal v-model:open="modalOpen" :title="editing ? '编辑公开链接' : '新建公开链接'" width="560" @ok="submit">
      <a-form layout="vertical">
        <a-form-item label="链接类型" required>
          <a-select v-model:value="form.kind" :disabled="Boolean(editing)" :options="toOptions(PUBLIC_LINK_KIND_LABELS)" />
        </a-form-item>
        <a-form-item label="授权策略">
          <a-input :value="authPolicyHint()" disabled />
        </a-form-item>
        <a-form-item label="标题">
          <a-input v-model:value="form.title" />
        </a-form-item>
        <a-row :gutter="12">
          <a-col :span="12">
            <a-form-item label="生效时间（选填）">
              <a-date-picker v-model:value="form.startAt" show-time style="width: 100%" />
            </a-form-item>
          </a-col>
          <a-col :span="12">
            <a-form-item label="失效时间（选填）">
              <a-date-picker v-model:value="form.endAt" show-time style="width: 100%" />
            </a-form-item>
          </a-col>
        </a-row>
        <a-form-item label="分享描述">
          <a-input v-model:value="form.shareDesc" />
        </a-form-item>
        <a-form-item label="分享图（不设置时使用默认图）">
          <div class="share-image-editor">
            <img class="share-image-preview" :src="form.shareImage || DEFAULT_SHARE_IMAGE" alt="分享图预览" />
            <div class="share-image-actions">
              <label class="upload-btn" :class="{ disabled: uploadingShareImage }">
                {{ uploadingShareImage ? '上传中...' : form.shareImage ? '更换图片' : '上传图片' }}
                <input
                  type="file"
                  accept="image/png,image/jpeg"
                  :disabled="uploadingShareImage"
                  @change="onShareImageChange"
                />
              </label>
              <a-button v-if="form.shareImage" size="small" @click="form.shareImage = ''">恢复默认图</a-button>
              <div class="muted">支持 PNG / JPG，建议 300×300 以上方形图片，不超过 2MB</div>
            </div>
          </div>
        </a-form-item>
        <a-form-item label="扩展配置 config（JSON，选填）">
          <a-textarea v-model:value="form.config" :rows="3" class="mono" placeholder='例如 {"schema_version":1}' />
        </a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>

<style scoped>
/* 单行省略，避免长文本把列宽撑变形 */
.cell-ellipsis {
  display: block;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.cell-nowrap {
  display: inline-block;
  white-space: nowrap;
}
.link-table :deep(.ant-table-cell) {
  vertical-align: middle;
}
.share-thumb {
  width: 44px;
  height: 44px;
  display: block;
  object-fit: cover;
  border: 1px solid #d9d9d9;
  border-radius: 4px;
}
.share-image-editor {
  display: flex;
  gap: 16px;
  align-items: flex-start;
}
.share-image-preview {
  width: 120px;
  height: 120px;
  object-fit: cover;
  border: 1px solid #d9d9d9;
  border-radius: 6px;
  background: #fafafa;
}
.share-image-actions {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 8px;
}
.upload-btn {
  display: inline-flex;
  align-items: center;
  height: 28px;
  padding: 0 12px;
  border: 1px solid #d9d9d9;
  border-radius: 4px;
  background: #fff;
  cursor: pointer;
  font-size: 14px;
}
.upload-btn.disabled { opacity: 0.6; cursor: not-allowed; }
.upload-btn input { display: none; }
</style>
