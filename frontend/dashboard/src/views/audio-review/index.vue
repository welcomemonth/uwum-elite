<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { Modal, message } from 'ant-design-vue'
import { PlusOutlined } from '@ant-design/icons-vue'
import {
  services,
  type audioreviewv1_AudioReviewItem,
  type audioreviewv1_AudioReviewSession,
  type audioreviewv1_AudioReviewSessionDetail,
  type eventv1_Event,
} from '../../services'
import { usePagedList } from '../../composables/usePagedList'
import PageHeader from '../../components/PageHeader.vue'
import SimplePager from '../../components/SimplePager.vue'
import { uploadMultipart } from '../../services/request'
import { copyText, h5Url } from '../../utils/clipboard'
import { formatTime } from '../../utils/format'
import { celEq, joinFilter } from '../../utils/filter'
import {
  AUDIO_REVIEW_SOURCE_COLORS,
  AUDIO_REVIEW_SOURCE_LABELS,
  colorOf,
  labelOf,
  toOptions,
} from '../../utils/labels'

const events = ref<eventv1_Event[]>([])
const titleKeyword = ref('')
const source = ref<string | undefined>()

const { rows, loading, pageIndex, hasPrev, hasNext, reload, load, next, prev } = usePagedList<audioreviewv1_AudioReviewSession>(
  async (pageToken) => {
    const res = await services.audioReview.ListAudioReviewSessions({
      pageSize: 20,
      pageToken,
      filter: joinFilter([
        celEq('title', titleKeyword.value.trim()),
        celEq('source', source.value),
      ]),
      orderBy: undefined,
    })
    return { rows: res.sessions ?? [], nextPageToken: res.nextPageToken }
  },
)

async function loadEvents() {
  const res = await services.event.ListEvents({
    pageSize: 100,
    pageToken: undefined,
    filter: undefined,
    orderBy: 'created_at desc',
  })
  events.value = res.events ?? []
}

onMounted(async () => {
  await Promise.all([loadEvents(), load()])
})

const eventName = (id?: string) => events.value.find((e) => e.id === id)?.name || id || '-'

const columns = [
  { title: '标题', dataIndex: 'title', key: 'title', width: 240 },
  { title: '来源', dataIndex: 'source', key: 'source', width: 110 },
  { title: '关联赛事', dataIndex: 'eventId', key: 'eventId', width: 220 },
  { title: '条目数', dataIndex: 'itemCount', key: 'itemCount', width: 90 },
  { title: '核对链接', key: 'link', width: 230 },
  { title: '操作', key: 'action', width: 270 },
]

function sessionLinkUrl(session?: audioreviewv1_AudioReviewSession) {
  const token = session?.link?.token
  if (!token) return ''
  return h5Url('audio_review', token)
}

async function copyLink(session?: audioreviewv1_AudioReviewSession) {
  const url = sessionLinkUrl(session)
  if (!url) return
  const ok = await copyText(url)
  if (ok) message.success('核对链接已复制')
  else message.warning('复制失败，请手动复制')
}

// 新建会话
const createOpen = ref(false)
const creating = ref(false)
const createForm = reactive({
  title: '',
  source: 'upload',
  eventId: undefined as string | undefined,
  coverImagePath: '',
})

function openCreate() {
  createForm.title = ''
  createForm.source = 'upload'
  createForm.eventId = undefined
  createForm.coverImagePath = ''
  createOpen.value = true
}

async function submitCreate() {
  if (!createForm.title.trim()) {
    message.warning('请输入会话标题')
    return
  }
  if (createForm.source === 'registration' && !createForm.eventId) {
    message.warning('赛事来源必须选择关联赛事')
    return
  }
  creating.value = true
  try {
    const created = await services.audioReview.CreateAudioReviewSession({
      title: createForm.title.trim(),
      source: createForm.source,
      eventId: createForm.eventId,
      coverImagePath: createForm.coverImagePath.trim() || undefined,
    })
    message.success('音频核对会话已创建')
    createOpen.value = false
    await reload()
    if (created.id) await openDetail(created)
  } finally {
    creating.value = false
  }
}

// 详情与管理
const detailOpen = ref(false)
const detail = ref<audioreviewv1_AudioReviewSessionDetail | undefined>()
const detailLoading = ref(false)
const selectedRowKeys = ref<string[]>([])
const uploading = ref(false)
const uploadDone = ref(0)
const uploadTotal = ref(0)

async function loadDetail(id?: string) {
  const sid = id || detail.value?.session?.id
  if (!sid) return
  detailLoading.value = true
  try {
    detail.value = await services.audioReview.GetAudioReviewSession({ id: sid })
    selectedRowKeys.value = []
  } finally {
    detailLoading.value = false
  }
}

async function openDetail(record: audioreviewv1_AudioReviewSession) {
  if (!record.id) return
  detailOpen.value = true
  detail.value = { session: record, items: [] }
  await loadDetail(record.id)
}

async function regenerateToken(session?: audioreviewv1_AudioReviewSession) {
  if (!session?.id) return
  Modal.confirm({
    title: '重新生成核对链接',
    content: '重新生成后旧链接立即失效，是否继续？',
    okText: '重新生成',
    cancelText: '取消',
    okButtonProps: { danger: true },
    onOk: async () => {
      await services.audioReview.RegenerateAudioReviewToken({ id: session.id as string })
      message.success('链接已重新生成')
      await reload()
      if (detailOpen.value && detail.value?.session?.id === session.id) await loadDetail(session.id)
    },
  })
}

function removeSession(session?: audioreviewv1_AudioReviewSession) {
  if (!session?.id) return
  Modal.confirm({
    title: '删除核对会话',
    content: `确定删除「${session.title || session.id}」吗？会话条目、关联链接与上传音频文件将一并删除。`,
    okText: '删除',
    cancelText: '取消',
    okButtonProps: { danger: true },
    onOk: async () => {
      await services.audioReview.DeleteAudioReviewSession({ id: session.id as string })
      message.success('已删除')
      if (detail.value?.session?.id === session.id) detailOpen.value = false
      await reload()
    },
  })
}

// 上传音频（仅 upload 来源）
function onUploadChange(event: Event) {
  const input = event.target as HTMLInputElement
  const files = Array.from(input.files ?? [])
  input.value = ''
  if (!files.length) return
  uploadFiles(files)
}

async function uploadFiles(files: File[]) {
  const sid = detail.value?.session?.id
  if (!sid) return
  uploading.value = true
  uploadDone.value = 0
  uploadTotal.value = files.length
  try {
    for (const file of files) {
      const form = new FormData()
      form.append('audio', file, file.name)
      await uploadMultipart<audioreviewv1_AudioReviewItem>(
        `v1/audio-review/sessions/${sid}/items`,
        form,
      )
      uploadDone.value += 1
    }
    message.success(`已上传 ${files.length} 个音频文件`)
    await loadDetail(sid)
    await reload()
  } finally {
    uploading.value = false
  }
}

const isUploadSession = computed(() => detail.value?.session?.source === 'upload')

const itemColumns = [
  { title: '排序', dataIndex: 'sortOrder', key: 'sortOrder', width: 70 },
  { title: '原始文件名', dataIndex: 'originalFilename', key: 'originalFilename', width: 220 },
  { title: '组别', dataIndex: 'groupName', key: 'groupName', width: 100 },
  { title: '编号', dataIndex: 'entryNo', key: 'entryNo', width: 90 },
  { title: '选手', dataIndex: 'playerName', key: 'playerName', width: 110 },
  { title: '节目', dataIndex: 'programName', key: 'programName', width: 200 },
  { title: '音频', key: 'audio', width: 120 },
  { title: '上传时间', dataIndex: 'createdAt', key: 'createdAt', width: 160 },
  { title: '操作', key: 'action', width: 140 },
]

const rowSelection = computed(() => {
  if (!isUploadSession.value) return undefined
  return {
    selectedRowKeys: selectedRowKeys.value,
    onChange: (keys: Array<string | number>) => {
      selectedRowKeys.value = keys.map(String)
    },
  }
})

// 编辑条目
const editOpen = ref(false)
const editForm = reactive({
  sessionId: '',
  itemId: '',
  groupName: '',
  entryNo: '',
  playerName: '',
  programName: '',
})

function openEdit(item: audioreviewv1_AudioReviewItem) {
  if (!item.id || !item.sessionId) return
  editForm.sessionId = item.sessionId
  editForm.itemId = item.id
  editForm.groupName = item.groupName || ''
  editForm.entryNo = item.entryNo || ''
  editForm.playerName = item.playerName || ''
  editForm.programName = item.programName || ''
  editOpen.value = true
}

async function saveEdit() {
  await services.audioReview.UpdateAudioReviewItem({
    sessionId: editForm.sessionId,
    itemId: editForm.itemId,
    groupName: editForm.groupName,
    entryNo: editForm.entryNo,
    playerName: editForm.playerName,
    programName: editForm.programName,
  })
  message.success('条目已更新')
  editOpen.value = false
  await loadDetail(editForm.sessionId)
}

function removeItem(item: audioreviewv1_AudioReviewItem) {
  if (!item.id || !item.sessionId) return
  Modal.confirm({
    title: '删除音频条目',
    content: `确定删除「${item.originalFilename || item.id}」吗？音频文件将一并删除。`,
    okText: '删除',
    cancelText: '取消',
    okButtonProps: { danger: true },
    onOk: async () => {
      await services.audioReview.DeleteAudioReviewItem({
        sessionId: item.sessionId as string,
        itemId: item.id as string,
      })
      message.success('已删除')
      await loadDetail(item.sessionId)
      await reload()
    },
  })
}

function batchRemove() {
  const sid = detail.value?.session?.id
  if (!sid || !selectedRowKeys.value.length) return
  Modal.confirm({
    title: '批量删除音频条目',
    content: `确定删除选中的 ${selectedRowKeys.value.length} 条音频吗？`,
    okText: '删除',
    cancelText: '取消',
    okButtonProps: { danger: true },
    onOk: async () => {
      const res = await services.audioReview.BatchDeleteAudioReviewItems({
        sessionId: sid,
        ids: selectedRowKeys.value,
      })
      message.success(`已删除 ${res.deleted ?? selectedRowKeys.value.length} 条`)
      await loadDetail(sid)
      await reload()
    },
  })
}
</script>

<template>
  <div>
    <PageHeader title="音频核对" subtitle="管理音频核对会话、上传与编辑音频条目、生成核对链接；面向用户的核对展示页不在后台上展示。">
      <template #extra>
        <a-button type="primary" @click="openCreate">
          <template #icon><PlusOutlined /></template>
          新建核对会话
        </a-button>
      </template>
    </PageHeader>

    <div class="table-card">
      <a-card :bordered="false">
        <div class="filter-bar">
          <a-input v-model:value="titleKeyword" allow-clear placeholder="标题（精确）" style="width: 220px" @press-enter="reload" />
          <a-select v-model:value="source" allow-clear placeholder="来源" style="width: 130px" :options="toOptions(AUDIO_REVIEW_SOURCE_LABELS)" />
          <a-button type="primary" :loading="loading" @click="reload">查询</a-button>
        </div>

        <a-table
          :columns="columns"
          :data-source="rows"
          :loading="loading"
          :pagination="false"
          :scroll="{ x: 1160 }"
          row-key="id"
          class="audio-table"
        >
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'title'">
              <!-- 标题过长时省略，悬停通过 title 展示完整内容 -->
              <div class="cell-ellipsis" :title="record.title || '-'">{{ record.title || '-' }}</div>
            </template>
            <template v-else-if="column.key === 'source'">
              <a-tag :color="colorOf(AUDIO_REVIEW_SOURCE_COLORS, record.source)">{{ labelOf(AUDIO_REVIEW_SOURCE_LABELS, record.source) }}</a-tag>
            </template>
            <template v-else-if="column.key === 'eventId'">
              <div class="cell-ellipsis" :title="record.eventId ? eventName(record.eventId) : '-'">
                {{ record.eventId ? eventName(record.eventId) : '-' }}
              </div>
            </template>
            <template v-else-if="column.key === 'itemCount'">
              <span class="cell-nowrap">{{ record.itemCount ?? 0 }}</span>
            </template>
            <template v-else-if="column.key === 'link'">
              <div class="mono cell-ellipsis" :title="sessionLinkUrl(record)">{{ record.link?.token || '-' }}</div>
              <a-space :size="8" style="margin-top: 2px">
                <a-button type="link" size="small" style="padding: 0" @click="copyLink(record)">复制链接</a-button>
                <a-tag v-if="record.link?.status && record.link.status !== 'active'" color="default">已停用</a-tag>
              </a-space>
            </template>
            <template v-else-if="column.key === 'action'">
              <a-space :size="4" wrap>
                <a-button type="link" size="small" style="padding: 0 4px" @click="openDetail(record)">管理 / 查看</a-button>
                <a-button type="link" size="small" style="padding: 0 4px" @click="regenerateToken(record)">重置链接</a-button>
                <a-button type="link" size="small" style="padding: 0 4px" danger @click="removeSession(record)">删除</a-button>
              </a-space>
            </template>
          </template>
        </a-table>
        <SimplePager :page-index="pageIndex" :has-prev="hasPrev" :has-next="hasNext" :loading="loading" @prev="prev" @next="next" />
      </a-card>
    </div>

    <!-- 新建会话 -->
    <a-modal v-model:open="createOpen" title="新建音频核对会话" @ok="submitCreate">
      <a-form layout="vertical">
        <a-form-item label="标题" required>
          <a-input v-model:value="createForm.title" placeholder="如 2027 春季赛音频核对" />
        </a-form-item>
        <a-form-item label="来源" required>
          <a-select v-model:value="createForm.source" :options="toOptions(AUDIO_REVIEW_SOURCE_LABELS)" />
        </a-form-item>
        <a-form-item :label="createForm.source === 'registration' ? '关联赛事（必填）' : '关联赛事（选填）'">
          <a-select
            v-model:value="createForm.eventId"
            allow-clear
            show-search
            option-filter-prop="label"
            placeholder="选择赛事"
            :options="events.map((e) => ({ label: e.name, value: e.id }))"
          />
        </a-form-item>
        <a-form-item label="封面图路径（选填）">
          <a-input v-model:value="createForm.coverImagePath" />
        </a-form-item>
        <div class="muted">上传来源可在会话中上传音频并维护条目字段；赛事来源会实时读取该赛事的报名资料音频。</div>
      </a-form>
    </a-modal>

    <!-- 会话详情与管理 -->
    <a-drawer v-model:open="detailOpen" :title="`音频核对 · ${detail?.session?.title || ''}`" width="980">
      <a-spin :spinning="detailLoading">
        <template v-if="detail?.session">
          <div class="filter-bar" style="justify-content: space-between">
            <a-space wrap>
              <a-tag :color="colorOf(AUDIO_REVIEW_SOURCE_COLORS, detail.session.source)">
                {{ labelOf(AUDIO_REVIEW_SOURCE_LABELS, detail.session.source) }}
              </a-tag>
              <a-tag v-if="detail.session.link?.status === 'active'" color="success">链接启用中</a-tag>
              <a-tag v-else color="default">链接已停用</a-tag>
              <span class="muted">条目 {{ detail.items?.length ?? detail.session.itemCount ?? 0 }}</span>
            </a-space>
            <a-space>
              <a-button size="small" @click="copyLink(detail.session)">复制核对链接</a-button>
              <a-button size="small" @click="regenerateToken(detail.session)">重置链接</a-button>
              <a-button size="small" @click="loadDetail(detail.session.id)">刷新</a-button>
            </a-space>
          </div>

          <div class="detail-grid">
            <div class="detail-item"><span class="label">标题</span><span class="value">{{ detail.session.title || '-' }}</span></div>
            <div class="detail-item"><span class="label">关联赛事</span><span class="value">{{ detail.session.eventId ? eventName(detail.session.eventId) : '-' }}</span></div>
            <div class="detail-item"><span class="label">会话 ID</span><span class="value mono">{{ detail.session.id }}</span></div>
            <div class="detail-item"><span class="label">核对链接</span><span class="value mono">{{ sessionLinkUrl(detail.session) || '-' }}</span></div>
            <div class="detail-item"><span class="label">封面图路径</span><span class="value">{{ detail.session.coverImagePath || '-' }}</span></div>
            <div class="detail-item"><span class="label">创建管理员 ID</span><span class="value mono">{{ detail.session.createdByAdminId || '-' }}</span></div>
          </div>

          <template v-if="isUploadSession">
            <div class="section-title">上传音频</div>
            <div class="filter-bar">
              <label class="upload-btn" :class="{ disabled: uploading }">
                {{ uploading ? `上传中 ${uploadDone}/${uploadTotal}` : '选择音频文件（可多选）' }}
                <input type="file" accept=".mp3,audio/mpeg" multiple :disabled="uploading" @change="onUploadChange" />
              </label>
              <a-button size="small" danger :disabled="!selectedRowKeys.length" @click="batchRemove">
                批量删除所选（{{ selectedRowKeys.length }}）
              </a-button>
              <span class="muted">建议命名：组别-编号-姓名-《节目名》.mp3</span>
            </div>

            <a-table
              :columns="itemColumns"
              :data-source="detail.items ?? []"
              :row-selection="rowSelection"
              :pagination="false"
              row-key="id"
              size="small"
              :scroll="{ x: 1210, y: 440 }"
            >
              <template #bodyCell="{ column, record }">
                <template v-if="column.key === 'originalFilename'">
                  <div class="cell-ellipsis" :title="record.originalFilename || '-'">{{ record.originalFilename || '-' }}</div>
                </template>
                <template v-else-if="column.key === 'groupName'">
                  <div class="cell-ellipsis" :title="record.groupName || '-'">{{ record.groupName || '-' }}</div>
                </template>
                <template v-else-if="column.key === 'playerName'">
                  <div class="cell-ellipsis" :title="record.playerName || '-'">{{ record.playerName || '-' }}</div>
                </template>
                <template v-else-if="column.key === 'programName'">
                  <div class="cell-ellipsis" :title="record.programName || '-'">{{ record.programName || '-' }}</div>
                </template>
                <template v-else-if="column.key === 'audio'">
                  <a v-if="record.audioUrl" :href="record.audioUrl" target="_blank" rel="noreferrer">试听 / 下载</a>
                  <span v-else>-</span>
                </template>
                <template v-else-if="column.key === 'createdAt'">
                  <span class="cell-nowrap">{{ formatTime(record.createdAt) }}</span>
                </template>
                <template v-else-if="column.key === 'action'">
                  <a-space :size="4">
                    <a-button type="link" size="small" style="padding: 0 4px" @click="openEdit(record)">编辑</a-button>
                    <a-button type="link" size="small" style="padding: 0 4px" danger @click="removeItem(record)">删除</a-button>
                  </a-space>
                </template>
              </template>
            </a-table>
          </template>

          <template v-else>
            <a-alert
              type="info"
              show-icon
              style="margin-top: 16px"
              message="赛事来源会话实时读取该赛事报名资料中的音频与节目名，不支持在此上传或编辑条目。"
            />
          </template>
        </template>
      </a-spin>
    </a-drawer>

    <a-modal v-model:open="editOpen" title="编辑音频条目" @ok="saveEdit">
      <a-form layout="vertical">
        <a-row :gutter="12">
          <a-col :span="12"><a-form-item label="组别"><a-input v-model:value="editForm.groupName" /></a-form-item></a-col>
          <a-col :span="12"><a-form-item label="编号"><a-input v-model:value="editForm.entryNo" /></a-form-item></a-col>
          <a-col :span="12"><a-form-item label="选手姓名"><a-input v-model:value="editForm.playerName" /></a-form-item></a-col>
          <a-col :span="12"><a-form-item label="节目名称"><a-input v-model:value="editForm.programName" /></a-form-item></a-col>
        </a-row>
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
.audio-table :deep(.ant-table-cell) {
  vertical-align: middle;
}
.upload-btn {
  display: inline-flex;
  align-items: center;
  height: 32px;
  padding: 0 12px;
  border: 1px solid #d9d9d9;
  border-radius: 6px;
  background: #fff;
  cursor: pointer;
  font-size: 14px;
}
.upload-btn.disabled { opacity: 0.6; cursor: not-allowed; }
.upload-btn input { display: none; }
</style>
