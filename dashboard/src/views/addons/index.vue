<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { Modal, message } from 'ant-design-vue'
import { PlusOutlined, SearchOutlined } from '@ant-design/icons-vue'
import { services, type addonv1_AddOnService } from '../../services'
import { useAuthStore } from '../../stores/auth'
import { usePagedList } from '../../composables/usePagedList'
import PageHeader from '../../components/PageHeader.vue'
import SimplePager from '../../components/SimplePager.vue'
import { centsToYuan, formatMoney, formatTime, yuanToCents } from '../../utils/format'
import { celKeyword } from '../../utils/filter'

const auth = useAuthStore()
const keyword = ref('')

const { rows, loading, pageIndex, hasPrev, hasNext, reload, load, next, prev } = usePagedList<addonv1_AddOnService>(
  async (pageToken) => {
    const res = await services.addOn.ListAddOnServices({
      pageSize: 20,
      pageToken,
      filter: celKeyword(['name', 'summary'], keyword.value),
      orderBy: 'created_at desc',
    })
    return { rows: res.addOnServices ?? [], nextPageToken: res.nextPageToken }
  },
)

onMounted(load)

const columns = [
  { title: '名称', dataIndex: 'name', key: 'name' },
  { title: '单价', dataIndex: 'price', key: 'price', width: 110 },
  { title: '摘要', dataIndex: 'summary', key: 'summary' },
  { title: '状态', dataIndex: 'enabled', key: 'enabled', width: 90 },
  { title: '更新时间', dataIndex: 'updatedAt', key: 'updatedAt', width: 150 },
  { title: '操作', key: 'action', width: 140 },
]

const modalOpen = ref(false)
const editingId = ref<string | undefined>()
const form = reactive({ name: '', priceYuan: 0, summary: '', detail: '', enabled: true })

function openCreate() {
  editingId.value = undefined
  form.name = ''
  form.priceYuan = 0
  form.summary = ''
  form.detail = ''
  form.enabled = true
  modalOpen.value = true
}

function openEdit(record: addonv1_AddOnService) {
  editingId.value = record.id
  form.name = record.name || ''
  form.priceYuan = centsToYuan(record.price)
  form.summary = record.summary || ''
  form.detail = record.detail || ''
  form.enabled = Boolean(record.enabled)
  modalOpen.value = true
}

async function submit() {
  if (!form.name.trim()) {
    message.warning('请输入服务名称')
    return
  }
  const payload = {
    name: form.name.trim(),
    price: yuanToCents(form.priceYuan),
    summary: form.summary.trim(),
    detail: form.detail.trim(),
    enabled: form.enabled,
  }
  if (editingId.value) {
    await services.addOn.UpdateAddOnService({ id: editingId.value, ...payload })
    message.success('更新成功')
  } else {
    await services.addOn.CreateAddOnService(payload)
    message.success('创建成功')
  }
  modalOpen.value = false
  await load()
}

function remove(record: addonv1_AddOnService) {
  if (!record.id) return
  Modal.confirm({
    title: '删除增值服务',
    content: `确定删除「${record.name}」吗？历史订单快照不受影响。`,
    okText: '删除',
    cancelText: '取消',
    okButtonProps: { danger: true },
    onOk: async () => {
      await services.addOn.DeleteAddOnService({ id: record.id as string })
      message.success('删除成功')
      await load()
    },
  })
}
</script>

<template>
  <div>
    <PageHeader title="增值服务" subtitle="维护全站统一的增值服务目录。">
      <template #extra>
        <a-button v-if="auth.isAdmin" type="primary" @click="openCreate">
          <template #icon><PlusOutlined /></template>
          新建服务
        </a-button>
      </template>
    </PageHeader>

    <div class="table-card">
      <a-card :bordered="false">
        <div class="filter-bar">
          <a-input v-model:value="keyword" allow-clear placeholder="名称 / 摘要" style="width: 220px" @press-enter="reload">
            <template #prefix><SearchOutlined /></template>
          </a-input>
          <a-button type="primary" :loading="loading" @click="reload">查询</a-button>
        </div>

        <a-table :columns="columns" :data-source="rows" :loading="loading" :pagination="false" row-key="id">
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'price'">{{ formatMoney(record.price) }}</template>
            <template v-else-if="column.key === 'enabled'">
              <a-tag :color="record.enabled ? 'success' : 'default'">{{ record.enabled ? '启用' : '停用' }}</a-tag>
            </template>
            <template v-else-if="column.key === 'updatedAt'">{{ formatTime(record.updatedAt) }}</template>
            <template v-else-if="column.key === 'summary'"><span class="ellipsis">{{ record.summary }}</span></template>
            <template v-else-if="column.key === 'action'">
              <a-space v-if="auth.isAdmin" :size="4">
                <a-button type="link" size="small" @click="openEdit(record)">编辑</a-button>
                <a-button type="link" size="small" danger @click="remove(record)">删除</a-button>
              </a-space>
              <span v-else class="muted">只读</span>
            </template>
          </template>
        </a-table>
        <SimplePager :page-index="pageIndex" :has-prev="hasPrev" :has-next="hasNext" :loading="loading" @prev="prev" @next="next" />
      </a-card>
    </div>

    <a-modal v-model:open="modalOpen" :title="editingId ? '编辑增值服务' : '新建增值服务'" @ok="submit">
      <a-form layout="vertical">
        <a-form-item label="名称" required><a-input v-model:value="form.name" /></a-form-item>
        <a-form-item label="单价（元 / 位）" required>
          <a-input-number v-model:value="form.priceYuan" :min="0" :precision="2" style="width: 100%" />
        </a-form-item>
        <a-form-item label="摘要"><a-input v-model:value="form.summary" /></a-form-item>
        <a-form-item label="详细说明"><a-textarea v-model:value="form.detail" :rows="3" /></a-form-item>
        <a-form-item label="启用"><a-switch v-model:checked="form.enabled" /></a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>
