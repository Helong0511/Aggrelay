<template>
  <div>
    <div class="page-head">
      <div>
        <h2 class="page-title">{{ $t('用户管理') }}</h2>
        <p class="page-subtitle">{{ $t('用户账号 · 注册审核 · 角色分配') }}</p>
      </div>
      <div class="head-actions">
        <el-button v-if="canManage" type="primary" @click="openCreate"><el-icon><Plus /></el-icon>{{ $t('新增用户') }}</el-button>
        <el-button @click="loadCurrent" :loading="loading"><el-icon><Refresh /></el-icon>{{ $t('刷新') }}</el-button>
      </div>
    </div>

    <el-tabs v-model="activeTab">
      <!-- 用户列表 -->
      <el-tab-pane :label="$t('用户列表')" name="users">
        <div class="card">
          <div class="filter-row">
            <el-input v-model="userQuery" :placeholder="$t('搜索用户名')" clearable style="width:240px" :prefix-icon="Search" @clear="reloadUsers" @keyup.enter="reloadUsers" />
            <el-button @click="reloadUsers"><el-icon><Search /></el-icon>{{ $t('查询') }}</el-button>
            <span class="small muted" style="margin-left:auto">{{ $t('本页') }} {{ users.length }} {{ $t('人') }}</span>
          </div>

          <el-table v-loading="loading" :data="users" stripe style="margin-top:12px">
            <el-table-column prop="username" :label="$t('用户名')" min-width="180">
              <template #default="{ row }">
                <span style="font-weight:500">{{ row.username }}</span>
                <el-tag v-if="row.id === auth.user?.user_id" size="small" type="primary" effect="light" style="margin-left:8px">{{ $t('我') }}</el-tag>
              </template>
            </el-table-column>
            <el-table-column :label="$t('角色')" width="140">
              <template #default="{ row }">
                <el-tag v-if="roleMap[row.id]" size="small" :type="roleTagType(roleMap[row.id])">{{ roleLabel(roleMap[row.id]) }}</el-tag>
                <span v-else class="muted small">{{ $t('未分配') }}</span>
              </template>
            </el-table-column>
            <el-table-column :label="$t('状态')" width="100">
              <template #default="{ row }">
                <el-tag size="small" :type="row.status === 'active' ? 'success' : 'danger'" effect="light">
                  {{ row.status === 'active' ? $t('正常') : $t('停用') }}
                </el-tag>
              </template>
            </el-table-column>
            <el-table-column :label="$t('创建时间')" width="180">
              <template #default="{ row }">{{ fmt(row.created_at) }}</template>
            </el-table-column>
            <el-table-column :label="$t('操作')" width="200" fixed="right">
              <template #default="{ row }">
                <template v-if="canManage && row.id !== auth.user?.user_id">
                  <el-button link type="primary" size="small" @click="openBind(row)">{{ $t('分配角色') }}</el-button>
                  <el-button v-if="roleMap[row.id]" link type="danger" size="small" @click="unbind(row)">{{ $t('移除角色') }}</el-button>
                </template>
                <span v-else class="muted small">—</span>
              </template>
            </el-table-column>
          </el-table>

          <div v-if="!loading && !users.length" style="text-align:center;padding:60px 0;color:var(--fg-muted)">
            <el-icon size="48" style="color:var(--border-strong)"><User /></el-icon>
            <p style="margin-top:12px">{{ $t('暂无用户') }}</p>
          </div>

          <div class="pager" v-if="userHasPrev || userHasNext">
            <el-button :disabled="!userHasPrev || loading" @click="goUserPrev">{{ $t('上一页') }}</el-button>
            <el-button :disabled="!userHasNext || loading" @click="goUserNext">{{ $t('下一页') }}</el-button>
          </div>
        </div>
      </el-tab-pane>

      <!-- 注册审核 -->
      <el-tab-pane :label="$t('注册审核')" name="registrations">
        <div class="card">
          <div class="filter-row">
            <el-select v-model="regStatus" style="width:150px" @change="reloadRegs">
              <el-option :label="$t('待审核')" value="pending" />
              <el-option :label="$t('已通过')" value="approved" />
              <el-option :label="$t('已驳回')" value="rejected" />
              <el-option :label="$t('全部')" value="" />
            </el-select>
            <el-button @click="reloadRegs"><el-icon><Search /></el-icon>{{ $t('查询') }}</el-button>
            <span class="small muted" style="margin-left:auto">{{ $t('本页') }} {{ registrations.length }} {{ $t('条') }}</span>
          </div>

          <el-table v-loading="loading" :data="registrations" stripe style="margin-top:12px">
            <el-table-column prop="username" :label="$t('申请用户名')" min-width="140" />
            <el-table-column prop="email" :label="$t('邮箱')" min-width="200" show-overflow-tooltip />
            <el-table-column :label="$t('状态')" width="100">
              <template #default="{ row }">
                <el-tag size="small" :type="regTagType(row.status)" effect="light">{{ regLabel(row.status) }}</el-tag>
              </template>
            </el-table-column>
            <el-table-column :label="$t('提交时间')" width="180">
              <template #default="{ row }">{{ fmt(row.submitted_at) }}</template>
            </el-table-column>
            <el-table-column :label="$t('审批人')" width="120">
              <template #default="{ row }">{{ row.reviewer_name || '—' }}</template>
            </el-table-column>
            <el-table-column :label="$t('审批时间')" width="180">
              <template #default="{ row }">{{ fmt(row.reviewed_at) || '—' }}</template>
            </el-table-column>
            <el-table-column :label="$t('操作')" width="180" fixed="right">
              <template #default="{ row }">
                <template v-if="row.status === 'pending'">
                  <el-button link type="success" size="small" @click="approve(row)">{{ $t('通过') }}</el-button>
                  <el-button link type="danger" size="small" @click="openReject(row)">{{ $t('驳回') }}</el-button>
                </template>
                <span v-else class="muted small">{{ $t('已处理') }}</span>
              </template>
            </el-table-column>
          </el-table>

          <div v-if="!loading && !registrations.length" style="text-align:center;padding:60px 0;color:var(--fg-muted)">
            <el-icon size="48" style="color:var(--border-strong)"><Stamp /></el-icon>
            <p style="margin-top:12px">{{ $t('暂无注册申请') }}</p>
          </div>

          <div class="pager" v-if="regHasPrev || regHasNext">
            <el-button :disabled="!regHasPrev || loading" @click="goRegPrev">{{ $t('上一页') }}</el-button>
            <el-button :disabled="!regHasNext || loading" @click="goRegNext">{{ $t('下一页') }}</el-button>
          </div>
        </div>
      </el-tab-pane>
    </el-tabs>

    <!-- 新增用户 -->
    <el-dialog v-model="createVisible" :title="$t('新增用户')" width="440px" :close-on-click-modal="false">
      <el-form label-position="top">
        <el-form-item :label="$t('用户名')">
          <el-input v-model="createForm.username" :placeholder="$t('3-128 字符，小写字母/数字/._-')" maxlength="128" />
        </el-form-item>
        <el-form-item :label="$t('初始密码')">
          <el-input v-model="createForm.password" type="password" show-password :placeholder="$t('至少 8 个字符')" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="createVisible = false">{{ $t('取消') }}</el-button>
        <el-button type="primary" :loading="creating" @click="create">{{ $t('创建') }}</el-button>
      </template>
    </el-dialog>

    <!-- 分配角色 -->
    <el-dialog v-model="bindVisible" :title="$t('分配角色')" width="400px" :close-on-click-modal="false">
      <el-form label-position="top">
        <el-form-item :label="$t('用户')">
          <el-input :model-value="bindUsername" disabled />
        </el-form-item>
        <el-form-item :label="$t('角色')">
          <el-select v-model="bindRole" style="width:100%">
            <el-option :label="$t('admin（管理员）')" value="admin" />
            <el-option :label="$t('member（成员）')" value="member" />
            <el-option :label="$t('viewer（只读）')" value="viewer" />
          </el-select>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="bindVisible = false">{{ $t('取消') }}</el-button>
        <el-button type="primary" :loading="binding" @click="submitBind">{{ $t('确定') }}</el-button>
      </template>
    </el-dialog>

    <!-- 驳回注册 -->
    <el-dialog v-model="rejectVisible" :title="$t('驳回注册申请')" width="440px" :close-on-click-modal="false">
      <el-form label-position="top">
        <el-form-item :label="$t('驳回原因')">
          <el-input v-model="rejectNote" type="textarea" :rows="3" :placeholder="$t('告知申请人被驳回的原因')" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="rejectVisible = false">{{ $t('取消') }}</el-button>
        <el-button type="danger" :loading="rejecting" @click="submitReject">{{ $t('驳回') }}</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup>
import { t } from '../i18n'
import { ref, reactive, computed, onMounted } from 'vue'
import notify from '../utils/notify'
import { Search, Plus, Refresh, User, Stamp } from '@element-plus/icons-vue'
import api from '../utils/request'
import { formatDateTime } from '../utils/datetime'
import { useAuthStore } from '../stores/auth'

const auth = useAuthStore()
const canManage = computed(() => auth.can('/api/v1/users', 'POST'))

const activeTab = ref('users')
const loading = ref(false)

const users = ref([])
const userQuery = ref('')
const userNextCursor = ref('')
const userPageCursors = ref([''])
const roleMap = ref({})

const registrations = ref([])
const regStatus = ref('pending')
const regNextCursor = ref('')
const regPageCursors = ref([''])

const createVisible = ref(false)
const creating = ref(false)
const createForm = reactive({ username: '', password: '' })

const bindVisible = ref(false)
const binding = ref(false)
const bindUserId = ref('')
const bindUsername = ref('')
const bindRole = ref('member')

const rejectVisible = ref(false)
const rejecting = ref(false)
const rejectId = ref('')
const rejectNote = ref('')

const userHasPrev = computed(() => userPageCursors.value.length > 1)
const userHasNext = computed(() => !!userNextCursor.value)
const regHasPrev = computed(() => regPageCursors.value.length > 1)
const regHasNext = computed(() => !!regNextCursor.value)

function fmt(v) { return formatDateTime(v) }
function roleLabel(r) { return { admin: t('管理员'), member: t('成员'), viewer: t('只读') }[r] || r }
function roleTagType(r) { return { admin: 'danger', member: 'primary', viewer: 'info' }[r] || 'info' }
function regLabel(s) { return { pending: t('待审核'), approved: t('已通过'), rejected: t('已驳回') }[s] || s }
function regTagType(s) { return { pending: 'warning', approved: 'success', rejected: 'danger' }[s] || 'info' }

async function loadUsers(cursor) {
  loading.value = true
  try {
    const params = { limit: 20 }
    if (cursor) params.cursor = cursor
    if (userQuery.value) params.q = userQuery.value
    const res = await api.get('/api/v1/users', { params })
    users.value = res.items || []
    userNextCursor.value = res.next_cursor || ''
  } catch {
    users.value = []
    userNextCursor.value = ''
  } finally { loading.value = false }
}

function reloadUsers() { userPageCursors.value = ['']; loadUsers('') }
function goUserNext() {
  if (!userNextCursor.value) return
  userPageCursors.value.push(userNextCursor.value)
  loadUsers(userNextCursor.value)
}
function goUserPrev() {
  if (userPageCursors.value.length <= 1) return
  userPageCursors.value.pop()
  loadUsers(userPageCursors.value[userPageCursors.value.length - 1])
}

async function loadRoles() {
  try {
    const res = await api.get('/api/v1/authz/roles')
    const map = {}
    for (const g of res.items || []) map[g.user_id] = g.role
    roleMap.value = map
  } catch { roleMap.value = {} }
}

async function loadRegs(cursor) {
  loading.value = true
  try {
    const params = { limit: 20 }
    if (cursor) params.cursor = cursor
    if (regStatus.value) params.status = regStatus.value
    const res = await api.get('/api/v1/registrations', { params })
    registrations.value = res.items || []
    regNextCursor.value = res.next_cursor || ''
  } catch {
    registrations.value = []
    regNextCursor.value = ''
  } finally { loading.value = false }
}

function reloadRegs() { regPageCursors.value = ['']; loadRegs('') }
function goRegNext() {
  if (!regNextCursor.value) return
  regPageCursors.value.push(regNextCursor.value)
  loadRegs(regNextCursor.value)
}
function goRegPrev() {
  if (regPageCursors.value.length <= 1) return
  regPageCursors.value.pop()
  loadRegs(regPageCursors.value[regPageCursors.value.length - 1])
}

function loadCurrent() {
  if (activeTab.value === 'users') { reloadUsers(); loadRoles() }
  else reloadRegs()
}

function openCreate() {
  Object.assign(createForm, { username: '', password: '' })
  createVisible.value = true
}

async function create() {
  const username = createForm.username.trim()
  if (!username) { notify.warning(t('请填写用户名')); return }
  if (!/^[a-z0-9._-]{3,128}$/.test(username)) { notify.warning(t('用户名仅支持小写字母、数字、点、下划线、连字符，长度 3-128')); return }
  if (createForm.password.length < 8) { notify.warning(t('初始密码至少 8 个字符')); return }
  creating.value = true
  try {
    await api.post('/api/v1/users', { username, password: createForm.password })
    notify.success(t('用户「{p0}」已创建，可在列表中分配角色', { p0: username }))
    createVisible.value = false
    reloadUsers()
  } finally { creating.value = false }
}

function openBind(row) {
  bindUserId.value = row.id
  bindUsername.value = row.username
  bindRole.value = roleMap.value[row.id] || 'member'
  bindVisible.value = true
}

async function submitBind() {
  binding.value = true
  try {
    await api.post('/api/v1/authz/roles', { user_id: bindUserId.value, role: bindRole.value })
    notify.success(t('已为「{p0}」分配 {p1} 角色', { p0: bindUsername.value, p1: bindRole.value }))
    bindVisible.value = false
    loadRoles()
  } finally { binding.value = false }
}

async function unbind(row) {
  const role = roleMap.value[row.id]
  if (!role) return
  const ok = await notify.confirm(t('移除「{p0}」的 {p1} 角色？移除后该用户将失去对应权限。', { p0: row.username, p1: role }), t('移除角色'), { type: 'warning' })
  if (!ok) return
  try {
    await api.delete('/api/v1/authz/roles', { data: { user_id: row.id, role } })
    notify.success(t('已移除角色'))
    loadRoles()
  } catch {}
}

async function approve(row) {
  const ok = await notify.confirm(t('通过「{p0}」的注册申请？通过后该用户即可登录。', { p0: row.username }), t('通过注册'), { type: 'success' })
  if (!ok) return
  try {
    await api.post(`/api/v1/registrations/${row.id}/approve`)
    notify.success(t('已通过注册申请'))
    reloadRegs()
  } catch {}
}

function openReject(row) {
  rejectId.value = row.id
  rejectNote.value = ''
  rejectVisible.value = true
}

async function submitReject() {
  if (!rejectNote.value.trim()) { notify.warning(t('请填写驳回原因')); return }
  rejecting.value = true
  try {
    await api.post(`/api/v1/registrations/${rejectId.value}/reject`, { note: rejectNote.value.trim() })
    notify.success(t('已驳回注册申请'))
    rejectVisible.value = false
    reloadRegs()
  } finally { rejecting.value = false }
}

onMounted(() => { reloadUsers(); loadRoles(); reloadRegs() })
</script>

<script>
export default { components: { Search, Plus, Refresh, User, Stamp } }
</script>

<style scoped>
.page-head { display:flex; justify-content:space-between; align-items:flex-start; margin-bottom:4px }
.head-actions { display:flex; gap:8px }
.filter-row { display:flex; gap:12px; align-items:center }
.pager { display:flex; justify-content:flex-end; gap:8px; margin-top:16px }
</style>
