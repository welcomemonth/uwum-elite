<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { message, Modal } from 'ant-design-vue'
import { PlusOutlined, SearchOutlined } from '@ant-design/icons-vue'
import { services, type Admin, type Admin_Status } from '../../services'

const loading = ref(false)
const deleting = ref(false)
const rows = ref<Admin[]>([])
const keyword = ref('')
const createOpen = ref(false)
const updateOpen = ref(false)

const createForm = reactive({
  name: '',
  email: '',
  password: '',
  access: 'user',
  status: 'ACTIVE' as Admin_Status,
})

const updateForm = reactive({
  id: '',
  name: '',
  email: '',
  password: '',
  access: '',
  status: 'ACTIVE' as Admin_Status,
})

const columns = [
  { title: '姓名', dataIndex: 'name', key: 'name' },
  { title: '邮箱', dataIndex: 'email', key: 'email' },
  { title: '权限', dataIndex: 'access', key: 'access' },
  { title: '状态', dataIndex: 'status', key: 'status' },
  { title: '创建时间', dataIndex: 'createdAt', key: 'createdAt' },
  { title: '操作', key: 'action', width: 180 },
]

function celString(value: string) {
  return `"${value.replace(/\\/g, '\\\\').replace(/"/g, '\\\\"')}"`
}

async function load() {
  loading.value = true
  try {
    const word = keyword.value.trim()
    const filter = word
      ? `name:${celString(word)} OR email:${celString(word)}`
      : undefined
    const result = await services.admin.ListAdmins({
      pageSize: 100,
      pageToken: undefined,
      filter,
      orderBy: 'created_at desc',
    })
    rows.value = result.admins ?? []
  } finally {
    loading.value = false
  }
}

onMounted(load)

async function createAdmin() {
  await services.admin.CreateAdmin({
    admin: {
      id: undefined,
      name: createForm.name,
      email: createForm.email,
      avatar: undefined,
      password: createForm.password,
      access: createForm.access,
      status: createForm.status,
      createdAt: undefined,
      updatedAt: undefined,
    },
  })
  message.success('创建成功')
  createOpen.value = false
  await load()
}

function openUpdate(record: Admin) {
  updateForm.id = record.id ?? ''
  updateForm.name = record.name ?? ''
  updateForm.email = record.email ?? ''
  updateForm.password = ''
  updateForm.access = record.access ?? ''
  updateForm.status = record.status ?? 'ACTIVE'
  updateOpen.value = true
}

async function updateAdmin() {
  await services.admin.UpdateAdmin({
    admin: {
      id: updateForm.id,
      name: updateForm.name,
      email: updateForm.email,
      avatar: undefined,
      password: updateForm.password || undefined,
      access: updateForm.access,
      status: updateForm.status,
      createdAt: undefined,
      updatedAt: undefined,
    },
    updateMask: updateForm.password
      ? 'name,email,password,access,status'
      : 'name,email,access,status',
  })
  message.success('更新成功')
  updateOpen.value = false
  await load()
}

async function removeAdmin(record: Admin) {
  if (!record.id) return
  deleting.value = true
  try {
    await services.admin.DeleteAdmin({ id: record.id })
    message.success('删除成功')
    await load()
  } finally {
    deleting.value = false
  }
}

function confirmDelete(record: Admin) {
  Modal.confirm({
    title: '删除管理员',
    content: `确定删除 ${record.name || record.email || record.id} 吗？`,
    okText: '删除',
    cancelText: '取消',
    okButtonProps: { danger: true, loading: deleting.value },
    onOk: () => removeAdmin(record),
  })
}
</script>

<template>
  <div class="page">
    <div class="page-header">
      <div>
        <h2>管理员</h2>
        <p>管理系统管理员账号与权限。</p>
      </div>
      <a-button type="primary" @click="createOpen = true">
        <template #icon><PlusOutlined /></template>
        新建管理员
      </a-button>
    </div>

    <a-card>
      <template #extra>
        <a-input-search
          v-model:value="keyword"
          allow-clear
          :loading="loading"
          placeholder="搜索姓名或邮箱"
          style="width: 280px"
          @search="load"
        >
          <template #prefix><SearchOutlined /></template>
        </a-input-search>
      </template>
      <a-table
        :columns="columns"
        :data-source="rows"
        :loading="loading"
        row-key="id"
        :pagination="false"
      >
        <template #bodyCell="{ column, record }">
          <template v-if="column.key === 'access'">
            <a-tag :color="record.access === 'admin' ? 'purple' : undefined">
              {{ record.access || '-' }}
            </a-tag>
          </template>
          <template v-else-if="column.key === 'status'">
            <a-tag :color="record.status === 'ACTIVE' ? 'success' : 'default'">
              {{ record.status || '-' }}
            </a-tag>
          </template>
          <template v-else-if="column.key === 'action'">
            <a-space>
              <a-button type="link" size="small" @click="openUpdate(record)">编辑</a-button>
              <a-button type="link" size="small" danger @click="confirmDelete(record)">删除</a-button>
            </a-space>
          </template>
        </template>
      </a-table>
      <p class="count">共 {{ rows.length }} 条（最多一次取回 100 条）</p>
    </a-card>

    <a-modal v-model:open="createOpen" title="新建管理员" @ok="createAdmin">
      <a-form :model="createForm" layout="vertical">
        <a-form-item label="姓名" name="name" :rules="[{ required: true }]">
          <a-input v-model:value="createForm.name" />
        </a-form-item>
        <a-form-item label="邮箱" name="email" :rules="[{ required: true, type: 'email' }]">
          <a-input v-model:value="createForm.email" />
        </a-form-item>
        <a-form-item label="密码" name="password" :rules="[{ required: true }]">
          <a-input-password v-model:value="createForm.password" />
        </a-form-item>
        <a-form-item label="权限" name="access">
          <a-select v-model:value="createForm.access" :options="[{ label: '管理员', value: 'admin' }, { label: '普通用户', value: 'user' }]" />
        </a-form-item>
      </a-form>
    </a-modal>

    <a-modal v-model:open="updateOpen" title="编辑管理员" @ok="updateAdmin">
      <a-form :model="updateForm" layout="vertical">
        <a-form-item label="姓名" name="name" :rules="[{ required: true }]">
          <a-input v-model:value="updateForm.name" />
        </a-form-item>
        <a-form-item label="邮箱" name="email" :rules="[{ required: true, type: 'email' }]">
          <a-input v-model:value="updateForm.email" />
        </a-form-item>
        <a-form-item label="密码（留空不修改）" name="password">
          <a-input-password v-model:value="updateForm.password" />
        </a-form-item>
        <a-form-item label="权限" name="access">
          <a-select v-model:value="updateForm.access" :options="[{ label: '管理员', value: 'admin' }, { label: '普通用户', value: 'user' }]" />
        </a-form-item>
        <a-form-item label="状态" name="status">
          <a-select v-model:value="updateForm.status" :options="[{ label: '启用', value: 'ACTIVE' }, { label: '停用', value: 'INACTIVE' }]" />
        </a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>

<style scoped>
.page-header { display: flex; align-items: center; justify-content: space-between; min-height: 64px; margin-bottom: 16px; }
.page-header h2 { margin: 0 0 4px; font-size: 20px; font-weight: 600; }
.page-header p { color: #6f7273; margin: 0; }
.count { color: #6f7273; font-size: 12px; margin: 12px 24px 0; }
:deep(.ant-card) { border: 1px solid #eaeaea; border-radius: 8px; }
:deep(.ant-card-body) { padding: 0; }
:deep(.ant-card-extra) { padding: 12px 24px; }
:deep(.ant-table-thead > tr > th:first-child),
:deep(.ant-table-tbody > tr > td:first-child) { padding-inline-start: 24px; }
:deep(.ant-table-thead > tr > th:last-child),
:deep(.ant-table-tbody > tr > td:last-child) { padding-inline-end: 24px; }
</style>
