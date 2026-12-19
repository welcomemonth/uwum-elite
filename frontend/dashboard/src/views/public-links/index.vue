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
  { title: '标题', dataIndex: 'title', key: 'title' },
  { title: '类型', dataIndex: 'kind', key: 'kind', width: 100 },
  { title: '授权策略', dataIndex: 'authPolicy', key: 'authPolicy', width: 130 },
  { title: '状态', dataIndex: 'status', key: 'status', width: 80 },
  { title: '访问链接', key: 'url' },
  { title: '有效期', key: 'validity', width: 230 },
  { title: '更新时间', dataIndex: 'updatedAt', key: 'updatedAt', width: 150 },
  { title: '操作', key: 'action', width: 230 },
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

        <a-table :columns="columns" :data-source="rows" :loading="loading" :pagination="false" row-key="id">
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'title'">{{ record.title || '-' }}</template>
            <template v-else-if="column.key === 'kind'">
              <a-tag :color="colorOf(PUBLIC_LINK_KIND_COLORS, record.kind)">{{ labelOf(PUBLIC_LINK_KIND_LABELS, record.kind) }}</a-tag>
            </template>
            <template v-else-if="column.key === 'authPolicy'">{{ labelOf(PUBLIC_LINK_AUTH_LABELS, record.authPolicy) }}</template>
            <template v-else-if="column.key === 'status'">
              <a-tag :color="record.status === 'active' ? 'success' : 'default'">{{ labelOf(PUBLIC_LINK_STATUS_LABELS, record.status) }}</a-tag>
            </template>
            <template v-else-if="column.key === 'url'">
              <div class="mono ellipsis" :title="h5Url(record.kind, record.token)">{{ h5Url(record.kind, record.token) }}</div>
            </template>
            <template v-else-if="column.key === 'validity'">
              <span class="muted">{{ formatTime(record.startAt) }} ~ {{ formatTime(record.endAt) }}</span>
            </template>
            <template v-else-if="column.key === 'updatedAt'">{{ formatTime(record.updatedAt) }}</template>
            <template v-else-if="column.key === 'action'">
              <a-space :size="4" wrap>
                <a-button type="link" size="small" @click="copyLink(record)">复制链接</a-button>
                <template v-if="auth.isAdmin">
                  <a-button type="link" size="small" @click="openEdit(record)">编辑</a-button>
                  <a-button type="link" size="small" :danger="record.status === 'active'" @click="confirmToggle(record)">
                    {{ record.status === 'active' ? '停用' : '启用' }}
                  </a-button>
                  <a-button type="link" size="small" danger @click="regenerate(record)">重置 token</a-button>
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
        <a-form-item label="分享图片路径">
          <a-input v-model:value="form.shareImage" />
        </a-form-item>
        <a-form-item label="扩展配置 config（JSON，选填）">
          <a-textarea v-model:value="form.config" :rows="3" class="mono" placeholder='例如 {"schema_version":1}' />
        </a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>
