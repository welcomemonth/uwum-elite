<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { Modal, message } from 'ant-design-vue'
import {
  services,
  type eventv1_Event,
  type rankingv1_Prize,
  type seasonv1_Season,
} from '../../services'
import { useAuthStore } from '../../stores/auth'
import PageHeader from '../../components/PageHeader.vue'
import { downloadFile } from '../../services/request'
import { centsToYuan, formatMoney, formatTime, yuanToCents } from '../../utils/format'
import {
  AWARD_LABELS,
  PRIZE_STATUS_COLORS,
  PRIZE_STATUS_LABELS,
  colorOf,
  labelOf,
  toOptions,
} from '../../utils/labels'

const auth = useAuthStore()
const seasons = ref<seasonv1_Season[]>([])
const events = ref<eventv1_Event[]>([])
const seasonId = ref<string | undefined>()
const eventId = ref<string | undefined>()
const status = ref<string | undefined>()
const rows = ref<rankingv1_Prize[]>([])
const loading = ref(false)
const exporting = ref(false)

async function loadRefs() {
  const [seasonRes, eventRes] = await Promise.all([
    services.season.ListSeasons({ pageSize: 100, pageToken: undefined, filter: undefined, orderBy: 'start_date desc' }),
    services.event.ListEvents({ pageSize: 100, pageToken: undefined, filter: undefined, orderBy: 'created_at desc' }),
  ])
  seasons.value = seasonRes.seasons ?? []
  events.value = eventRes.events ?? []
}

async function load() {
  loading.value = true
  try {
    const res = await services.ranking.ListPrizes({
      seasonId: seasonId.value,
      eventId: eventId.value,
      status: status.value,
    })
    rows.value = res.prizes ?? []
  } finally {
    loading.value = false
  }
}

onMounted(async () => {
  await loadRefs()
  await load()
})

const seasonName = (id?: string) => seasons.value.find((s) => s.id === id)?.name || id || '-'
const eventName = (id?: string) => events.value.find((e) => e.id === id)?.name || id || '-'

const columns = [
  { title: '赛季', dataIndex: 'seasonId', key: 'seasonId' },
  { title: '赛事', dataIndex: 'eventId', key: 'eventId' },
  { title: '选手 ID', dataIndex: 'playerId', key: 'playerId', width: 130 },
  { title: '奖项', dataIndex: 'award', key: 'award', width: 100 },
  { title: '机构', dataIndex: 'institutionName', key: 'institutionName' },
  { title: '金额', dataIndex: 'amount', key: 'amount', width: 110 },
  { title: '状态', dataIndex: 'status', key: 'status', width: 100 },
  { title: '发放时间', dataIndex: 'grantedAt', key: 'grantedAt', width: 150 },
  { title: '备注', dataIndex: 'granteeNote', key: 'granteeNote' },
  { title: '操作', key: 'action', width: 150 },
]

const amountOpen = ref(false)
const amountForm = reactive({ id: '', amountYuan: 0, note: '' })

function openAmount(record: rankingv1_Prize) {
  if (!record.id) return
  amountForm.id = record.id
  amountForm.amountYuan = centsToYuan(record.amount)
  amountForm.note = record.granteeNote || ''
  amountOpen.value = true
}

async function saveAmount() {
  await services.ranking.UpdatePrize({
    id: amountForm.id,
    amount: yuanToCents(amountForm.amountYuan),
    note: amountForm.note,
  })
  message.success('奖金金额已更新')
  amountOpen.value = false
  await load()
}

const grantOpen = ref(false)
const grantForm = reactive({ id: '', note: '' })

function openGrant(record: rankingv1_Prize) {
  if (!record.id) return
  grantForm.id = record.id
  grantForm.note = ''
  grantOpen.value = true
}

async function grant() {
  await services.ranking.GrantPrize({ id: grantForm.id, note: grantForm.note.trim() })
  message.success('已登记发放')
  grantOpen.value = false
  await load()
}

function confirmGrant(record: rankingv1_Prize) {
  if (!record.id) return
  Modal.confirm({
    title: '登记奖金已发放',
    content: `确认奖金 ${formatMoney(record.amount)} 已现场发放？`,
    okText: '下一步',
    cancelText: '取消',
    onOk: () => openGrant(record),
  })
}

async function exportPrizes() {
  exporting.value = true
  try {
    const params = new URLSearchParams()
    if (seasonId.value) params.set('season_id', seasonId.value)
    if (eventId.value) params.set('event_id', eventId.value)
    if (status.value) params.set('status', status.value)
    const qs = params.toString()
    await downloadFile(`v1/prizes/export${qs ? `?${qs}` : ''}`, 'prizes.xlsx')
    message.success('导出已开始')
  } finally {
    exporting.value = false
  }
}
</script>

<template>
  <div>
    <PageHeader title="奖金管理" subtitle="查看奖金核算明细，调整金额并登记发放。">
      <template #extra>
        <a-button v-if="auth.isAdmin" :loading="exporting" @click="exportPrizes">导出发放表</a-button>
      </template>
    </PageHeader>

    <div class="table-card">
      <a-card :bordered="false">
        <div class="filter-bar">
          <a-select v-model:value="seasonId" allow-clear show-search option-filter-prop="label" placeholder="赛季" style="width: 180px" :options="seasons.map((s) => ({ label: s.name, value: s.id }))" />
          <a-select v-model:value="eventId" allow-clear show-search option-filter-prop="label" placeholder="赛事" style="width: 220px" :options="events.map((e) => ({ label: e.name, value: e.id }))" />
          <a-select v-model:value="status" allow-clear placeholder="状态" style="width: 120px" :options="toOptions(PRIZE_STATUS_LABELS)" />
          <a-button type="primary" :loading="loading" @click="load">查询</a-button>
        </div>

        <a-table :columns="columns" :data-source="rows" :loading="loading" :pagination="false" row-key="id">
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'seasonId'">{{ seasonName(record.seasonId) }}</template>
            <template v-else-if="column.key === 'eventId'">{{ eventName(record.eventId) }}</template>
            <template v-else-if="column.key === 'playerId'"><span class="mono">{{ record.playerId }}</span></template>
            <template v-else-if="column.key === 'award'">{{ labelOf(AWARD_LABELS, record.award) }}</template>
            <template v-else-if="column.key === 'amount'">{{ formatMoney(record.amount) }}</template>
            <template v-else-if="column.key === 'status'">
              <a-tag :color="colorOf(PRIZE_STATUS_COLORS, record.status)">{{ labelOf(PRIZE_STATUS_LABELS, record.status) }}</a-tag>
            </template>
            <template v-else-if="column.key === 'grantedAt'">{{ formatTime(record.grantedAt) }}</template>
            <template v-else-if="column.key === 'action'">
              <a-space v-if="auth.isAdmin && record.status === 'pending'" :size="4">
                <a-button type="link" size="small" @click="openAmount(record)">调金额</a-button>
                <a-button type="link" size="small" @click="confirmGrant(record)">发放登记</a-button>
              </a-space>
              <span v-else class="muted">-</span>
            </template>
          </template>
        </a-table>
      </a-card>
    </div>

    <a-modal v-model:open="amountOpen" title="调整奖金金额" @ok="saveAmount">
      <a-form layout="vertical">
        <a-form-item label="金额（元）">
          <a-input-number v-model:value="amountForm.amountYuan" :min="0" :precision="2" style="width: 100%" />
        </a-form-item>
        <a-form-item label="备注">
          <a-textarea v-model:value="amountForm.note" :rows="2" />
        </a-form-item>
      </a-form>
    </a-modal>

    <a-modal v-model:open="grantOpen" title="登记奖金发放" @ok="grant">
      <a-form layout="vertical">
        <a-form-item label="领取人 / 代领人 / 备注">
          <a-textarea v-model:value="grantForm.note" :rows="2" />
        </a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>
