<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { message } from 'ant-design-vue'
import { PlusOutlined, SearchOutlined } from '@ant-design/icons-vue'
import { services, type institutionv1_Institution } from '../../services'
import { usePagedList } from '../../composables/usePagedList'
import PageHeader from '../../components/PageHeader.vue'
import SimplePager from '../../components/SimplePager.vue'
import { formatRate, formatTime } from '../../utils/format'
import { celEq, celKeyword, joinFilter } from '../../utils/filter'
import {
  INSTITUTION_STATUS_COLORS,
  INSTITUTION_STATUS_LABELS,
  colorOf,
  labelOf,
  toOptions,
} from '../../utils/labels'

const keyword = ref('')
const status = ref<string | undefined>()

const { rows, loading, pageIndex, hasPrev, hasNext, reload, load, next, prev } = usePagedList<institutionv1_Institution>(
  async (pageToken) => {
    const res = await services.institution.ListInstitutions({
      pageSize: 20,
      pageToken,
      filter: joinFilter([
        celKeyword(['name', 'short_name', 'referral_code', 'contact_name'], keyword.value),
        celEq('status', status.value),
      ]),
      orderBy: 'created_at desc',
    })
    return { rows: res.institutions ?? [], nextPageToken: res.nextPageToken }
  },
)

onMounted(load)

const columns = [
  { title: '机构名称', dataIndex: 'name', key: 'name' },
  { title: '简称', dataIndex: 'shortName', key: 'shortName', width: 120 },
  { title: '联系人', dataIndex: 'contactName', key: 'contactName', width: 100 },
  { title: '联系电话', dataIndex: 'contactPhone', key: 'contactPhone', width: 130 },
  { title: '推荐码', dataIndex: 'referralCode', key: 'referralCode', width: 100 },
  { title: '默认返点', dataIndex: 'commissionRate', key: 'commissionRate', width: 100 },
  { title: '状态', dataIndex: 'status', key: 'status', width: 90 },
  { title: '创建时间', dataIndex: 'createdAt', key: 'createdAt', width: 140 },
  { title: '操作', key: 'action', width: 220 },
]

const modalOpen = ref(false)
const editingId = ref<string | undefined>()
const editingOriginal = ref<institutionv1_Institution | undefined>()
const form = reactive({
  name: '',
  shortName: '',
  contactName: '',
  contactPhone: '',
  referralCode: '',
  commissionRatePercent: 10,
})

function openCreate() {
  editingId.value = undefined
  editingOriginal.value = undefined
  form.name = ''
  form.shortName = ''
  form.contactName = ''
  form.contactPhone = ''
  form.referralCode = ''
  form.commissionRatePercent = 10
  modalOpen.value = true
}

function openEdit(record: institutionv1_Institution) {
  editingId.value = record.id
  editingOriginal.value = record
  form.name = record.name || ''
  form.shortName = record.shortName || ''
  form.contactName = record.contactName || ''
  form.contactPhone = record.contactPhone || ''
  form.referralCode = record.referralCode || ''
  form.commissionRatePercent = (record.commissionRate ?? 0) / 100
  modalOpen.value = true
}

async function submit() {
  if (!form.name.trim()) {
    message.warning('请输入机构名称')
    return
  }
  const rateBp = Math.round(form.commissionRatePercent * 100)
  if (editingId.value) {
    const base = editingOriginal.value
    await services.institution.UpdateInstitution({
      id: editingId.value,
      institution: {
        id: editingId.value,
        name: form.name.trim(),
        shortName: form.shortName.trim(),
        contactName: form.contactName.trim(),
        contactPhone: form.contactPhone.trim(),
        referralCode: form.referralCode.trim(),
        commissionRate: rateBp,
        status: base?.status,
        createdAt: base?.createdAt,
        updatedAt: base?.updatedAt,
      },
      updateMask: undefined,
    })
    message.success('更新成功')
  } else {
    await services.institution.CreateInstitution({
      name: form.name.trim(),
      shortName: form.shortName.trim(),
      contactName: form.contactName.trim(),
      contactPhone: form.contactPhone.trim(),
      referralCode: form.referralCode.trim(),
      commissionRate: rateBp,
    })
    message.success('创建成功')
  }
  modalOpen.value = false
  await load()
}

async function updateStatus(record: institutionv1_Institution, target: string) {
  if (!record.id) return
  const label = labelOf(INSTITUTION_STATUS_LABELS, target)
  await services.institution.UpdateInstitutionStatus({ id: record.id, status: target })
  message.success(`已${label}`)
  await load()
}
</script>

<template>
  <div>
    <PageHeader title="机构列表" subtitle="维护机构基础信息、默认返点比例与审核状态。">
      <template #extra>
        <a-button type="primary" @click="openCreate">
          <template #icon><PlusOutlined /></template>
          新建机构
        </a-button>
      </template>
    </PageHeader>

    <div class="table-card">
      <a-card :bordered="false">
        <div class="filter-bar">
          <a-input v-model:value="keyword" allow-clear placeholder="机构名称 / 简称 / 推荐码 / 联系人" style="width: 260px" @press-enter="reload">
            <template #prefix><SearchOutlined /></template>
          </a-input>
          <a-select v-model:value="status" allow-clear placeholder="状态" style="width: 140px" :options="toOptions(INSTITUTION_STATUS_LABELS)" />
          <a-button type="primary" :loading="loading" @click="reload">查询</a-button>
        </div>

        <a-table :columns="columns" :data-source="rows" :loading="loading" :pagination="false" row-key="id">
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'commissionRate'">{{ formatRate(record.commissionRate) }}</template>
            <template v-else-if="column.key === 'status'">
              <a-tag :color="colorOf(INSTITUTION_STATUS_COLORS, record.status)">{{ labelOf(INSTITUTION_STATUS_LABELS, record.status) }}</a-tag>
            </template>
            <template v-else-if="column.key === 'createdAt'">{{ formatTime(record.createdAt) }}</template>
            <template v-else-if="column.key === 'action'">
              <a-space :size="4" wrap>
                <a-button type="link" size="small" @click="openEdit(record)">编辑</a-button>
                <a-button v-if="record.status === 'pending'" type="link" size="small" @click="updateStatus(record, 'active')">审核通过</a-button>
                <a-button v-if="record.status !== 'disabled'" type="link" size="small" danger @click="updateStatus(record, 'disabled')">停用</a-button>
                <a-button v-if="record.status === 'disabled'" type="link" size="small" @click="updateStatus(record, 'pending')">重新启用</a-button>
              </a-space>
            </template>
          </template>
        </a-table>
        <SimplePager :page-index="pageIndex" :has-prev="hasPrev" :has-next="hasNext" :loading="loading" @prev="prev" @next="next" />
      </a-card>
    </div>

    <a-modal v-model:open="modalOpen" :title="editingId ? '编辑机构' : '新建机构'" @ok="submit">
      <a-form layout="vertical">
        <a-form-item label="机构全称" required><a-input v-model:value="form.name" /></a-form-item>
        <a-row :gutter="12">
          <a-col :span="12"><a-form-item label="简称"><a-input v-model:value="form.shortName" /></a-form-item></a-col>
          <a-col :span="12"><a-form-item label="推荐码"><a-input v-model:value="form.referralCode" /></a-form-item></a-col>
          <a-col :span="12"><a-form-item label="联系人"><a-input v-model:value="form.contactName" /></a-form-item></a-col>
          <a-col :span="12"><a-form-item label="联系电话"><a-input v-model:value="form.contactPhone" /></a-form-item></a-col>
          <a-col :span="12">
            <a-form-item label="默认返点比例（%）">
              <a-input-number v-model:value="form.commissionRatePercent" :min="0" :max="100" :precision="2" style="width: 100%" />
            </a-form-item>
          </a-col>
        </a-row>
      </a-form>
    </a-modal>
  </div>
</template>
