<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { Modal, message } from 'ant-design-vue'
import { PlusOutlined, SearchOutlined } from '@ant-design/icons-vue'
import { services, type Admin } from '../../services'
import { usePagedList } from '../../composables/usePagedList'
import PageHeader from '../../components/PageHeader.vue'
import SimplePager from '../../components/SimplePager.vue'
import { formatTime } from '../../utils/format'
import { celEq, celKeyword, joinFilter } from '../../utils/filter'
import {
  ADMIN_STATUS_LABELS,
  ROLE_LABELS,
  labelOf,
  toOptions,
} from '../../utils/labels'

const keyword = ref('')
const role = ref<string | undefined>()
const status = ref<string | undefined>()

const { rows, loading, pageIndex, hasPrev, hasNext, reload, load, next, prev } = usePagedList<Admin>(
  async (pageToken) => {
    const res = await services.admin.ListAdmins({
      pageSize: 20,
      pageToken,
      filter: joinFilter([
        celKeyword(['username', 'name'], keyword.value),
        celEq('role', role.value),
        celEq('status', status.value),
      ]),
      orderBy: 'created_at desc',
    })
    return { rows: res.admins ?? [], nextPageToken: res.nextPageToken }
  },
)

onMounted(load)

const columns = [
  { title: '用户名', dataIndex: 'username', key: 'username', width: 140 },
  { title: '姓名', dataIndex: 'name', key: 'name', width: 120 },
  { title: '角色', dataIndex: 'role', key: 'role', width: 120 },
  { title: '状态', dataIndex: 'status', key: 'status', width: 90 },
  { title: '最近登录', dataIndex: 'lastLoginAt', key: 'lastLoginAt', width: 150 },
  { title: '创建时间', dataIndex: 'createdAt', key: 'createdAt', width: 150 },
  { title: '操作', key: 'action', width: 150 },
]

const modalOpen = ref(false)
const editing = ref<Admin | undefined>()
const form = reactive({ username: '', name: '', role: 'cs', password: '', status: 'active' })

function openCreate() {
  editing.value = undefined
  form.username = ''
  form.name = ''
  form.role = 'cs'
  form.password = ''
  form.status = 'active'
  modalOpen.value = true
}

function openEdit(record: Admin) {
  editing.value = record
  form.username = record.username || ''
  form.name = record.name || ''
  form.role = record.role || 'cs'
  form.password = ''
  form.status = record.status || 'active'
  modalOpen.value = true
}

async function submit() {
  if (!form.username.trim()) {
    message.warning('请输入用户名')
    return
  }
  if (editing.value?.id) {
    if (form.password && form.password.length < 6) {
      message.warning('密码长度至少 6 位')
      return
    }
    await services.admin.UpdateAdmin({
      admin: {
        id: editing.value.id,
        username: form.username.trim(),
        name: form.name.trim(),
        role: form.role,
        password: form.password || undefined,
        status: form.status,
        lastLoginAt: undefined,
        createdAt: undefined,
        updatedAt: undefined,
      },
      updateMask: form.password ? 'username,name,role,status,password' : 'username,name,role,status',
    })
    message.success('更新成功')
  } else {
    if (form.password.length < 6) {
      message.warning('密码长度至少 6 位')
      return
    }
    await services.admin.CreateAdmin({
      admin: {
        id: undefined,
        username: form.username.trim(),
        name: form.name.trim(),
        role: form.role,
        password: form.password,
        status: undefined,
        lastLoginAt: undefined,
        createdAt: undefined,
        updatedAt: undefined,
      },
    })
    message.success('创建成功')
  }
  modalOpen.value = false
  await load()
}

async function remove(record: Admin) {
  if (!record.id) return
  Modal.confirm({
    title: '停用账号',
    content: `确定停用管理员「${record.username || record.name}」吗？停用后其登录状态立即失效。`,
    okText: '停用',
    cancelText: '取消',
    okButtonProps: { danger: true },
    onOk: async () => {
      await services.admin.DeleteAdmin({ id: record.id as string })
      message.success('已停用')
      await load()
    },
  })
}
</script>

<template>
  <div>
    <PageHeader title="账号与权限" subtitle="仅超级管理员可管理后台管理员账号。">
      <template #extra>
        <a-button type="primary" @click="openCreate">
          <template #icon><PlusOutlined /></template>
          新建账号
        </a-button>
      </template>
    </PageHeader>

    <div class="table-card">
      <a-card :bordered="false">
        <div class="filter-bar">
          <a-input v-model:value="keyword" allow-clear placeholder="用户名 / 姓名" style="width: 200px" @press-enter="reload">
            <template #prefix><SearchOutlined /></template>
          </a-input>
          <a-select v-model:value="role" allow-clear placeholder="角色" style="width: 130px" :options="toOptions(ROLE_LABELS)" />
          <a-select v-model:value="status" allow-clear placeholder="状态" style="width: 110px" :options="toOptions(ADMIN_STATUS_LABELS)" />
          <a-button type="primary" :loading="loading" @click="reload">查询</a-button>
        </div>

        <a-table :columns="columns" :data-source="rows" :loading="loading" :pagination="false" row-key="id">
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'role'">
              <a-tag color="purple">{{ labelOf(ROLE_LABELS, record.role) }}</a-tag>
            </template>
            <template v-else-if="column.key === 'status'">
              <a-tag :color="record.status === 'active' ? 'success' : 'default'">{{ labelOf(ADMIN_STATUS_LABELS, record.status) }}</a-tag>
            </template>
            <template v-else-if="column.key === 'lastLoginAt'">{{ formatTime(record.lastLoginAt) }}</template>
            <template v-else-if="column.key === 'createdAt'">{{ formatTime(record.createdAt) }}</template>
            <template v-else-if="column.key === 'action'">
              <a-space :size="4">
                <a-button type="link" size="small" @click="openEdit(record)">编辑</a-button>
                <a-button v-if="record.status === 'active'" type="link" size="small" danger @click="remove(record)">停用</a-button>
              </a-space>
            </template>
          </template>
        </a-table>
        <SimplePager :page-index="pageIndex" :has-prev="hasPrev" :has-next="hasNext" :loading="loading" @prev="prev" @next="next" />
      </a-card>
    </div>

    <a-modal v-model:open="modalOpen" :title="editing ? '编辑账号' : '新建账号'" @ok="submit">
      <a-form layout="vertical">
        <a-form-item label="用户名" required><a-input v-model:value="form.username" /></a-form-item>
        <a-form-item label="姓名"><a-input v-model:value="form.name" /></a-form-item>
        <a-form-item label="角色" required>
          <a-select v-model:value="form.role" :options="toOptions(ROLE_LABELS)" />
        </a-form-item>
        <a-form-item :label="editing ? '新密码（留空不修改，至少 6 位）' : '初始密码（至少 6 位）'" :required="!editing">
          <a-input-password v-model:value="form.password" />
        </a-form-item>
        <a-form-item v-if="editing" label="状态">
          <a-select v-model:value="form.status" :options="toOptions(ADMIN_STATUS_LABELS)" />
        </a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>
