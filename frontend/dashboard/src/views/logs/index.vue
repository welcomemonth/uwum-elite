<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { services, type Admin, type systemv1_AdminLog } from '../../services'
import { useAuthStore } from '../../stores/auth'
import { usePagedList } from '../../composables/usePagedList'
import PageHeader from '../../components/PageHeader.vue'
import SimplePager from '../../components/SimplePager.vue'
import { formatJson, formatTime } from '../../utils/format'
import { loadAllAdmins } from '../../utils/lookups'

const auth = useAuthStore()
const admins = ref<Admin[]>([])
const adminId = ref<string | undefined>()
const action = ref('')
const targetType = ref('')
const targetId = ref('')

const { rows, loading, pageIndex, hasPrev, hasNext, reload, load, next, prev } = usePagedList<systemv1_AdminLog>(
  async (pageToken) => {
    const res = await services.system.ListAdminLogs({
      pageSize: 20,
      pageToken,
      adminId: adminId.value || undefined,
      action: action.value.trim() || undefined,
      targetType: targetType.value.trim() || undefined,
      targetId: targetId.value.trim() || undefined,
    })
    return { rows: res.logs ?? [], nextPageToken: res.nextPageToken }
  },
)

async function loadAdmins() {
  // 仅超管有权限读取管理员列表；普通管理员保留手动输入
  if (!auth.isSuperAdmin) return
  try {
    admins.value = await loadAllAdmins()
  } catch {
    admins.value = []
  }
}

onMounted(async () => {
  await Promise.all([loadAdmins(), load()])
})

const columns = [
  { title: '时间', dataIndex: 'createdAt', key: 'createdAt', width: 160 },
  { title: '操作人', dataIndex: 'adminName', key: 'adminName', width: 120 },
  { title: '动作', dataIndex: 'action', key: 'action', width: 220 },
  { title: '目标类型', dataIndex: 'targetType', key: 'targetType', width: 120 },
  { title: '目标 ID', dataIndex: 'targetId', key: 'targetId', width: 260 },
  { title: '详情', dataIndex: 'detail', key: 'detail' },
]

const detailOpen = ref(false)
const detail = ref<systemv1_AdminLog | undefined>()

function openDetail(record: systemv1_AdminLog) {
  detail.value = record
  detailOpen.value = true
}
</script>

<template>
  <div>
    <PageHeader title="操作日志" subtitle="全站关键写操作留痕，只追加不可删除。" />

    <div class="table-card">
      <a-card :bordered="false">
        <div class="filter-bar">
          <a-select
            v-if="auth.isSuperAdmin && admins.length"
            v-model:value="adminId"
            allow-clear
            show-search
            option-filter-prop="label"
            placeholder="操作人"
            style="width: 200px"
            :options="admins.map((a) => ({ label: `${a.name || a.username || '-'}（${a.username || '-'}）`, value: a.id }))"
          />
          <a-input v-else v-model:value="adminId" allow-clear placeholder="操作人 ID" style="width: 280px" @press-enter="reload" />
          <a-input v-model:value="action" allow-clear placeholder="动作（如 admin.event.create）" style="width: 220px" @press-enter="reload" />
          <a-input v-model:value="targetType" allow-clear placeholder="目标类型" style="width: 140px" @press-enter="reload" />
          <a-input v-model:value="targetId" allow-clear placeholder="目标 ID" style="width: 280px" @press-enter="reload" />
          <a-button type="primary" :loading="loading" @click="reload">查询</a-button>
        </div>

        <a-table :columns="columns" :data-source="rows" :loading="loading" :pagination="false" row-key="id" size="small">
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'createdAt'">{{ formatTime(record.createdAt) }}</template>
            <template v-else-if="column.key === 'adminName'">{{ record.adminName || '系统' }}</template>
            <template v-else-if="column.key === 'targetId'"><span class="mono">{{ record.targetId }}</span></template>
            <template v-else-if="column.key === 'detail'">
              <a-button type="link" size="small" @click="openDetail(record)">查看</a-button>
            </template>
          </template>
        </a-table>
        <SimplePager :page-index="pageIndex" :has-prev="hasPrev" :has-next="hasNext" :loading="loading" @prev="prev" @next="next" />
      </a-card>
    </div>

    <a-drawer v-model:open="detailOpen" title="日志详情" width="620">
      <template v-if="detail">
        <div class="detail-grid" style="margin-bottom: 12px">
          <div class="detail-item"><span class="label">时间</span><span class="value">{{ formatTime(detail.createdAt) }}</span></div>
          <div class="detail-item"><span class="label">操作人</span><span class="value">{{ detail.adminName || '系统' }}（{{ detail.adminId || '-' }}）</span></div>
          <div class="detail-item"><span class="label">动作</span><span class="value mono">{{ detail.action }}</span></div>
          <div class="detail-item"><span class="label">目标</span><span class="value mono">{{ detail.targetType }} / {{ detail.targetId }}</span></div>
        </div>
        <pre class="detail-pre">{{ formatJson(detail.detail) || '-' }}</pre>
      </template>
    </a-drawer>
  </div>
</template>

<style scoped>
.detail-pre {
  background: #fafafa;
  border: 1px solid #eaeaea;
  border-radius: 6px;
  padding: 12px;
  font-size: 12px;
  line-height: 1.6;
  white-space: pre-wrap;
  word-break: break-all;
  margin: 0;
}
</style>
