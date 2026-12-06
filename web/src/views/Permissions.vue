<template>
  <div>
    <div class="page-head">
      <div>
        <h2 class="page-title">{{ $t('权限策略') }}</h2>
        <p class="page-subtitle">{{ $t('基于角色的访问控制 · 角色绑定与资源授权') }}</p>
      </div>
      <div class="head-actions">
        <el-button @click="loadAll" :loading="loading"><el-icon><Refresh /></el-icon>{{ $t('刷新') }}</el-button>
        <el-button type="primary" @click="openAddPerm"><el-icon><Plus /></el-icon>{{ $t('新增权限') }}</el-button>
      </div>
    </div>

    <el-row :gutter="16">
      <el-col :xs="24" :md="10">
        <div class="card">
          <div class="card-head">
            <div>
              <div class="card-title">{{ $t('角色绑定') }}</div>
              <div class="card-sub">{{ $t('用户与角色的对应关系') }}</div>
            </div>
            <el-button size="small" @click="openBindRole"><el-icon><Plus /></el-icon>{{ $t('绑定角色') }}</el-button>
          </div>
          <el-table :data="groups" size="small" stripe v-loading="loading" :empty-text="$t('暂无角色绑定')">
            <el-table-column :label="$t('用户名')" min-width="150">
              <template #default="{ row }">
                <span>{{ row.username || $t('未知用户') }}</span>
              </template>
            </el-table-column>
            <el-table-column :label="$t('角色')" width="110">
              <template #default="{ row }">
                <el-tag size="small" :type="roleType(row.role)">{{ row.role }}</el-tag>
              </template>
            </el-table-column>
            <el-table-column :label="$t('操作')" width="80" fixed="right">
              <template #default="{ row }">
                <el-button link type="danger" size="small" @click="unbind(row)">{{ $t('解绑') }}</el-button>
              </template>
            </el-table-column>
          </el-table>
        </div>
      </el-col>

      <el-col :xs="24" :md="14">
        <div class="card">
          <div class="card-head">
            <div>
              <div class="card-title">{{ $t('权限策略') }}</div>
              <div class="card-sub">{{ $t('角色 → 资源对象 → 操作动作') }}</div>
            </div>
          </div>
          <el-table :data="policies" size="small" stripe v-loading="loading" :empty-text="$t('暂无权限策略')">
            <el-table-column :label="$t('角色')" width="100">
              <template #default="{ row }">
                <el-tag size="small" :type="roleType(row.role)">{{ row.role }}</el-tag>
              </template>
            </el-table-column>
            <el-table-column prop="object" :label="$t('资源对象')" min-width="220" show-overflow-tooltip />
            <el-table-column :label="$t('动作')" width="90">
              <template #default="{ row }">
                <el-tag size="small" :type="methodType(row.action)">{{ row.action }}</el-tag>
              </template>
            </el-table-column>
            <el-table-column :label="$t('操作')" width="80" fixed="right">
              <template #default="{ row }">
                <el-button link type="danger" size="small" @click="delPerm(row)">{{ $t('删除') }}</el-button>
              </template>
            </el-table-column>
          </el-table>
        </div>
      </el-col>
    </el-row>

    <!-- 新增权限 -->
    <el-dialog v-model="permVisible" :title="$t('新增权限策略')" width="440px" :close-on-click-modal="false">
      <el-form label-position="top">
        <el-form-item :label="$t('角色')">
          <el-select v-model="perm.role" style="width:100%">
            <el-option :label="$t('admin（管理员）')" value="admin" />
            <el-option :label="$t('member（成员）')" value="member" />
            <el-option :label="$t('viewer（只读）')" value="viewer" />
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('资源对象')">
          <el-input v-model="perm.object" placeholder="/api/v1/files" />
        </el-form-item>
        <el-form-item :label="$t('操作动作')">
          <el-select v-model="perm.action" style="width:100%">
            <el-option :label="$t('GET（读取）')" value="GET" />
            <el-option :label="$t('POST（创建）')" value="POST" />
            <el-option :label="$t('PUT（更新）')" value="PUT" />
            <el-option :label="$t('DELETE（删除）')" value="DELETE" />
          </el-select>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="permVisible = false">{{ $t('取消') }}</el-button>
        <el-button type="primary" :loading="submitting" @click="submitPerm">{{ $t('添加') }}</el-button>
      </template>
    </el-dialog>

    <!-- 绑定角色 -->
    <el-dialog v-model="bindVisible" :title="$t('绑定角色')" width="440px" :close-on-click-modal="false">
      <el-form label-position="top">
        <el-form-item :label="$t('用户')">
          <el-select v-model="bind.user_id" style="width:100%" filterable :placeholder="$t('选择用户')">
            <el-option v-for="u in users" :key="u.id" :label="u.username" :value="u.id" />
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('角色')">
          <el-select v-model="bind.role" style="width:100%">
            <el-option :label="$t('admin（管理员）')" value="admin" />
            <el-option :label="$t('member（成员）')" value="member" />
            <el-option :label="$t('viewer（只读）')" value="viewer" />
          </el-select>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="bindVisible = false">{{ $t('取消') }}</el-button>
        <el-button type="primary" :loading="binding" @click="submitBind">{{ $t('绑定') }}</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup>
import { t } from '../i18n'
import { ref, reactive, onMounted } from 'vue'
import { Plus, Refresh } from '@element-plus/icons-vue'
import api from '../utils/request'
import notify from '../utils/notify'

const loading = ref(false)
const groups = ref([])
const policies = ref([])
const users = ref([])

const permVisible = ref(false)
const submitting = ref(false)
const perm = reactive({ role: 'member', object: '/api/v1/files', action: 'GET' })

const bindVisible = ref(false)
const binding = ref(false)
const bind = reactive({ user_id: '', role: 'member' })

async function loadAll() {
  loading.value = true
  try {
    const [roleRes, permRes, userRes] = await Promise.all([
      api.get('/api/v1/authz/roles').catch(() => ({ items: [] })),
      api.get('/api/v1/authz/permissions').catch(() => ({ items: [] })),
      api.get('/api/v1/users', { params: { limit: 200 } }).catch(() => ({ items: [] }))
    ])
    groups.value = roleRes.items || []
    policies.value = permRes.items || []
    users.value = userRes.items || []
  } finally {
    loading.value = false
  }
}

function openAddPerm() {
  Object.assign(perm, { role: 'member', object: '/api/v1/files', action: 'GET' })
  permVisible.value = true
}

async function submitPerm() {
  if (!perm.object || !perm.action) { notify.warning(t('请填写资源对象与动作')); return }
  submitting.value = true
  try {
    await api.post('/api/v1/authz/permissions', { role: perm.role, object: perm.object, action: perm.action })
    notify.success(t('权限已添加'))
    permVisible.value = false
    await loadAll()
  } finally {
    submitting.value = false
  }
}

function openBindRole() {
  Object.assign(bind, { user_id: '', role: 'member' })
  bindVisible.value = true
}

async function submitBind() {
  if (!bind.user_id) { notify.warning(t('请选择用户')); return }
  binding.value = true
  try {
    await api.post('/api/v1/authz/roles', { user_id: bind.user_id, role: bind.role })
    notify.success(t('角色已绑定'))
    bindVisible.value = false
    await loadAll()
  } finally {
    binding.value = false
  }
}

async function unbind(row) {
  const ok = await notify.confirm(t('解绑用户「{p0}」的 {p1} 角色？', { p0: row.username || t('未知用户'), p1: row.role }), t('解绑角色'))
  if (!ok) return
  try {
    await api.delete('/api/v1/authz/roles', { data: { user_id: row.user_id, role: row.role } })
    notify.success(t('已解绑'))
    await loadAll()
  } catch {}
}

async function delPerm(row) {
  const ok = await notify.confirm(t('删除 {p0} 对 {p1} 的 {p2} 权限？', { p0: row.role, p1: row.object, p2: row.action }), t('删除权限'))
  if (!ok) return
  try {
    await api.delete('/api/v1/authz/permissions', { data: { role: row.role, object: row.object, action: row.action } })
    notify.success(t('已删除'))
    await loadAll()
  } catch {}
}

function roleType(r) { return { admin: 'danger', member: 'info', viewer: 'success' }[r] || 'info' }
function methodType(m) { return { GET: 'success', POST: 'primary', PUT: 'warning', DELETE: 'danger' }[m] || 'info' }

onMounted(loadAll)
</script>
