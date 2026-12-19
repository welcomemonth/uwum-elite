<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { Modal, message } from 'ant-design-vue'
import { PlusOutlined } from '@ant-design/icons-vue'
import {
  services,
  type eventv1_Event,
  type institutionv1_Institution,
  type institutionv1_InstitutionEventRate,
} from '../../services'
import PageHeader from '../../components/PageHeader.vue'
import { formatRate, formatTime } from '../../utils/format'

const events = ref<eventv1_Event[]>([])
const institutions = ref<institutionv1_Institution[]>([])
const eventId = ref<string | undefined>()
const rates = ref<institutionv1_InstitutionEventRate[]>([])
const loading = ref(false)

async function loadRefs() {
  const [eventRes, instRes] = await Promise.all([
    services.event.ListEvents({ pageSize: 100, pageToken: undefined, filter: undefined, orderBy: 'created_at desc' }),
    services.institution.ListInstitutions({ pageSize: 100, pageToken: undefined, filter: undefined, orderBy: 'name' }),
  ])
  events.value = eventRes.events ?? []
  institutions.value = instRes.institutions ?? []
}

async function loadRates() {
  if (!eventId.value) {
    rates.value = []
    return
  }
  loading.value = true
  try {
    const res = await services.institutionRate.ListInstitutionEventRatesByEvent({ eventId: eventId.value })
    rates.value = res.rates ?? []
  } finally {
    loading.value = false
  }
}

onMounted(async () => {
  await loadRefs()
  if (events.value.length) {
    eventId.value = events.value[0].id
    await loadRates()
  }
})

const institutionName = (id?: string) => institutions.value.find((i) => i.id === id)?.name || id || '-'

const columns = [
  { title: '机构', dataIndex: 'institutionId', key: 'institutionId' },
  { title: '赛事专属返点比例', dataIndex: 'commissionRate', key: 'commissionRate', width: 160 },
  { title: '更新时间', dataIndex: 'updatedAt', key: 'updatedAt', width: 150 },
  { title: '操作', key: 'action', width: 140 },
]

const modalOpen = ref(false)
const form = reactive({ institutionId: undefined as string | undefined, ratePercent: 10 })

function openSet() {
  form.institutionId = undefined
  form.ratePercent = 10
  modalOpen.value = true
}

async function save() {
  if (!eventId.value || !form.institutionId) {
    message.warning('请选择赛事与机构')
    return
  }
  await services.institutionRate.SetInstitutionEventRate({
    eventId: eventId.value,
    institutionId: form.institutionId,
    commissionRate: Math.round(form.ratePercent * 100),
  })
  message.success('已保存赛事专属比例')
  modalOpen.value = false
  await loadRates()
}

function remove(record: institutionv1_InstitutionEventRate) {
  if (!record.institutionId || !eventId.value) return
  Modal.confirm({
    title: '删除赛事专属比例',
    content: `删除后将恢复使用机构默认返点比例，确定删除「${institutionName(record.institutionId)}」的专属比例吗？`,
    okText: '删除',
    cancelText: '取消',
    okButtonProps: { danger: true },
    onOk: async () => {
      await services.institutionRate.DeleteInstitutionEventRate({
        eventId: eventId.value as string,
        institutionId: record.institutionId as string,
      })
      message.success('已删除')
      await loadRates()
    },
  })
}
</script>

<template>
  <div>
    <PageHeader title="赛事返点比例" subtitle="按赛事为单个机构设置专属返点比例，优先级高于机构默认比例。">
      <template #extra>
        <a-button type="primary" :disabled="!eventId" @click="openSet">
          <template #icon><PlusOutlined /></template>
          设置专属比例
        </a-button>
      </template>
    </PageHeader>

    <div class="table-card">
      <a-card :bordered="false">
        <div class="filter-bar">
          <a-select
            v-model:value="eventId"
            show-search
            option-filter-prop="label"
            placeholder="请选择赛事"
            style="width: 280px"
            :options="events.map((e) => ({ label: e.name, value: e.id }))"
            @change="loadRates"
          />
          <a-button type="primary" :loading="loading" @click="loadRates">查询</a-button>
        </div>

        <a-table :columns="columns" :data-source="rates" :loading="loading" :pagination="false" row-key="id">
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'institutionId'">{{ institutionName(record.institutionId) }}</template>
            <template v-else-if="column.key === 'commissionRate'">{{ formatRate(record.commissionRate) }}</template>
            <template v-else-if="column.key === 'updatedAt'">{{ formatTime(record.updatedAt) }}</template>
            <template v-else-if="column.key === 'action'">
              <a-button type="link" size="small" danger @click="remove(record)">删除</a-button>
            </template>
          </template>
        </a-table>
      </a-card>
    </div>

    <a-modal v-model:open="modalOpen" title="设置赛事专属返点比例" @ok="save">
      <a-form layout="vertical">
        <a-form-item label="机构" required>
          <a-select v-model:value="form.institutionId" show-search option-filter-prop="label" :options="institutions.map((i) => ({ label: i.name, value: i.id }))" />
        </a-form-item>
        <a-form-item label="返点比例（%）" required>
          <a-input-number v-model:value="form.ratePercent" :min="0" :max="100" :precision="2" style="width: 100%" />
        </a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>
