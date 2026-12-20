<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { Modal, message } from 'ant-design-vue'
import { PlusOutlined } from '@ant-design/icons-vue'
import {
  services,
  type institutionv1_Institution,
  type institutionv1_InstitutionAccount,
} from '../../services'
import { usePagedList } from '../../composables/usePagedList'
import PageHeader from '../../components/PageHeader.vue'
import SimplePager from '../../components/SimplePager.vue'
import { formatTime } from '../../utils/format'
import { celEq, celKeyword, joinFilter } from '../../utils/filter'
import {
  INSTITUTION_ACCOUNT_STATUS_LABELS,
  labelOf,
  toOptions,
} from '../../utils/labels'

const institutions = ref<institutionv1_Institution[]>([])
const keyword = ref('')
const status = ref<string | undefined>()
const institutionId = ref<string | undefined>()

const { rows, loading, pageIndex, hasPrev, hasNext, reload, load, next, prev } = usePagedList<institutionv1_InstitutionAccount>(
  async (pageToken) => {
    const res = await services.institutionAccount.ListInstitutionAccounts({
      pageSize: 20,
      pageToken,
      filter: joinFilter([
        celEq('institution_id', institutionId.value),
        celKeyword(['login_phone', 'display_name'], keyword.value),
        celEq('status', status.value),
      ]),
      orderBy: 'created_at desc',
    })
    return { rows: res.accounts ?? [], nextPageToken: res.nextPageToken }
  },
)

async function loadInstitutions() {
  const res = await services.institution.ListInstitutions({
    pageSize: 100,
    pageToken: undefined,
    filter: undefined,
    orderBy: 'name',
  })
  institutions.value = res.institutions ?? []
}

onMounted(async () => {
  await Promise.all([loadInstitutions(), load()])
})

const institutionName = (id?: string) => institutions.value.find((i) => i.id === id)?.name || id || '-'

const columns = [
  { title: '所属机构', dataIndex: 'institutionId', key: 'institutionId' },
  { title: '登录手机号', dataIndex: 'loginPhoneMasked', key: 'loginPhoneMasked', width: 140 },
  { title: '显示名称', dataIndex: 'displayName', key: 'displayName', width: 130 },
  { title: '状态', dataIndex: 'status', key: 'status', width: 90 },
  { title: '最近登录', dataIndex: 'lastLoginAt', key: 'lastLoginAt', width: 150 },
  { title: '创建时间', dataIndex: 'createdAt', key: 'createdAt', width: 150 },
  { title: '操作', key: 'action', width: 260 },
]

const modalOpen = ref(false)
const editing = ref<institutionv1_InstitutionAccount | undefined>()
const form = reactive({
  institutionId: undefined as string | undefined,
  loginPhone: '',
  password: '',
  displayName: '',
})

function openCreate() {
  editing.value = undefined
  form.institutionId = undefined
  form.loginPhone = ''
  form.password = ''
  form.displayName = ''
  modalOpen.value = true
}

function openEdit(record: institutionv1_InstitutionAccount) {
  editing.value = record
  form.institutionId = record.institutionId
  form.loginPhone = ''
  form.password = ''
  form.displayName = record.displayName || ''
  modalOpen.value = true
}

async function submit() {
  if (editing.value?.id) {
    const id = editing.value.id
    const phone = form.loginPhone.trim()
    await services.institutionAccount.UpdateInstitutionAccount({
      id,
      account: {
        id,
        institutionId: editing.value.institutionId,
        loginPhone: phone || undefined,
        loginPhoneMasked: undefined,
        password: undefined,
        displayName: form.displayName.trim(),
        status: undefined,
        lastLoginAt: undefined,
        createdAt: undefined,
        updatedAt: undefined,
        wechatBound: undefined,
        wechatNickname: undefined,
        wechatAvatarUrl: undefined,
      },
      updateMask: phone ? 'displayName,loginPhone' : 'displayName',
    })
    message.success('更新成功')
  } else {
    if (!form.institutionId || !form.loginPhone.trim() || !form.password) {
      message.warning('请填写机构、登录手机号与初始密码')
      return
    }
    await services.institutionAccount.CreateInstitutionAccount({
      account: {
        id: undefined,
        institutionId: form.institutionId,
        loginPhone: form.loginPhone.trim(),
        loginPhoneMasked: undefined,
        password: form.password,
        displayName: form.displayName.trim(),
        status: undefined,
        lastLoginAt: undefined,
        createdAt: undefined,
        updatedAt: undefined,
        wechatBound: undefined,
        wechatNickname: undefined,
        wechatAvatarUrl: undefined,
      },
    })
    message.success('创建成功')
  }
  modalOpen.value = false
  await load()
}

async function toggle(record: institutionv1_InstitutionAccount) {
  if (!record.id) return
  if (record.status === 'active') {
    await services.institutionAccount.DisableInstitutionAccount({ id: record.id })
    message.success('已停用')
  } else {
    await services.institutionAccount.EnableInstitutionAccount({ id: record.id })
    message.success('已启用')
  }
  await load()
}

const resetOpen = ref(false)
const resetForm = reactive({ id: '', password: '' })

function openReset(record: institutionv1_InstitutionAccount) {
  if (!record.id) return
  resetForm.id = record.id
  resetForm.password = ''
  resetOpen.value = true
}

async function resetPassword() {
  if (!resetForm.password) {
    message.warning('请输入新密码')
    return
  }
  await services.institutionAccount.ResetInstitutionAccountPassword({
    id: resetForm.id,
    password: resetForm.password,
  })
  message.success('密码已重置')
  resetOpen.value = false
}

function confirmToggle(record: institutionv1_InstitutionAccount) {
  Modal.confirm({
    title: record.status === 'active' ? '停用机构账号' : '启用机构账号',
    content: `确定${record.status === 'active' ? '停用' : '启用'}账号 ${record.loginPhoneMasked || record.id} 吗？`,
    okText: '确认',
    cancelText: '取消',
    onOk: () => toggle(record),
  })
}
</script>

<template>
  <div>
    <PageHeader title="机构账号" subtitle="后台维护机构登录账号（机构端登录入口不在本后台）。">
      <template #extra>
        <a-button type="primary" @click="openCreate">
          <template #icon><PlusOutlined /></template>
          新建机构账号
        </a-button>
      </template>
    </PageHeader>

    <div class="table-card">
      <a-card :bordered="false">
        <div class="filter-bar">
          <a-select
            v-model:value="institutionId"
            allow-clear
            show-search
            option-filter-prop="label"
            placeholder="所属机构"
            style="width: 220px"
            :options="institutions.map((i) => ({ label: i.name, value: i.id }))"
          />
          <a-input v-model:value="keyword" allow-clear placeholder="手机号 / 显示名称" style="width: 200px" @press-enter="reload" />
          <a-select v-model:value="status" allow-clear placeholder="状态" style="width: 120px" :options="toOptions(INSTITUTION_ACCOUNT_STATUS_LABELS)" />
          <a-button type="primary" :loading="loading" @click="reload">查询</a-button>
        </div>

        <a-table :columns="columns" :data-source="rows" :loading="loading" :pagination="false" row-key="id">
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'institutionId'">{{ institutionName(record.institutionId) }}</template>
            <template v-else-if="column.key === 'status'">
              <a-tag :color="record.status === 'active' ? 'success' : 'default'">{{ labelOf(INSTITUTION_ACCOUNT_STATUS_LABELS, record.status) }}</a-tag>
            </template>
            <template v-else-if="column.key === 'lastLoginAt'">{{ formatTime(record.lastLoginAt) }}</template>
            <template v-else-if="column.key === 'createdAt'">{{ formatTime(record.createdAt) }}</template>
            <template v-else-if="column.key === 'action'">
              <a-space :size="4" wrap>
                <a-button type="link" size="small" @click="openEdit(record)">编辑</a-button>
                <a-button type="link" size="small" @click="openReset(record)">重置密码</a-button>
                <a-button type="link" size="small" :danger="record.status === 'active'" @click="confirmToggle(record)">
                  {{ record.status === 'active' ? '停用' : '启用' }}
                </a-button>
              </a-space>
            </template>
          </template>
        </a-table>
        <SimplePager :page-index="pageIndex" :has-prev="hasPrev" :has-next="hasNext" :loading="loading" @prev="prev" @next="next" />
      </a-card>
    </div>

    <a-modal v-model:open="modalOpen" :title="editing ? '编辑机构账号' : '新建机构账号'" @ok="submit">
      <a-form layout="vertical">
        <a-form-item label="所属机构" required>
          <a-select
            v-model:value="form.institutionId"
            :disabled="Boolean(editing)"
            show-search
            option-filter-prop="label"
            :options="institutions.map((i) => ({ label: i.name, value: i.id }))"
          />
        </a-form-item>
        <a-form-item :label="editing ? '新登录手机号（留空不修改）' : '登录手机号'" :required="!editing">
          <a-input v-model:value="form.loginPhone" />
        </a-form-item>
        <a-form-item v-if="!editing" label="初始密码" required>
          <a-input-password v-model:value="form.password" />
        </a-form-item>
        <a-form-item label="显示名称">
          <a-input v-model:value="form.displayName" />
        </a-form-item>
      </a-form>
    </a-modal>

    <a-modal v-model:open="resetOpen" title="重置密码" @ok="resetPassword">
      <a-form layout="vertical">
        <a-form-item label="新密码" required>
          <a-input-password v-model:value="resetForm.password" />
        </a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>
