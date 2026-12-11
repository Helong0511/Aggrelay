<template>
  <div>
    <div class="page-head">
      <div>
        <h2 class="page-title">{{ $t('用户管理') }}</h2>
        <p class="page-subtitle">{{ $t('用户账号 · 详细设置 · 角色授权 · 注册审核') }}</p>
      </div>
      <div class="head-actions">
        <el-button v-permission="{ object: '/api/v1/users', action: 'POST' }" type="primary" @click="openCreate">
          <el-icon><Plus /></el-icon>{{ $t('新增用户') }}
        </el-button>
        <el-button @click="loadCurrent" :loading="loading"><el-icon><Refresh /></el-icon>{{ $t('刷新') }}</el-button>
      </div>
    </div>

    <el-tabs v-model="activeTab" @tab-change="onTabChange">
      <el-tab-pane :label="$t('用户列表')" name="users">
        <div class="card">
          <div class="filter-row">
            <el-input
              v-model="userQuery"
              :placeholder="$t('搜索用户名')"
              clearable
              style="width: 220px"
              :prefix-icon="Search"
              @clear="reloadUsers"
              @keyup.enter="reloadUsers"
            />
            <el-button @click="reloadUsers"><el-icon><Search /></el-icon>{{ $t('查询') }}</el-button>
            <el-select v-model="roleFilter" clearable :placeholder="$t('全部角色')" style="width: 140px" @change="onFilterChange">
              <el-option :label="$t('未分配')" value="__none__" />
              <el-option v-for="r in roleOptions" :key="r.name" :label="roleLabel(r)" :value="r.name" />
            </el-select>
            <el-select v-model="statusFilter" clearable :placeholder="$t('全部状态')" style="width: 140px" @change="onFilterChange">
              <el-option :label="$t('正常')" value="active" />
              <el-option :label="$t('待激活')" value="pending" />
              <el-option :label="$t('冻结')" value="frozen" />
              <el-option :label="$t('停用')" value="disabled" />
              <el-option :label="$t('注销中')" value="closing" />
              <el-option :label="$t('已注销')" value="closed" />
              <el-option :label="$t('锁定')" value="locked" />
            </el-select>
            <el-select v-model="subjectFilter" clearable :placeholder="$t('全部主体类型')" style="width: 150px" @change="onFilterChange">
              <el-option v-for="type in subjectTypes" :key="type.name" :label="$t(type.label)" :value="type.name" />
            </el-select>
            <el-button size="small" @click="saveView">{{ $t('保存当前视图') }}</el-button>
            <el-button size="small" @click="restoreView">{{ $t('恢复已保存视图') }}</el-button>
            <span class="small muted filter-count">{{ $t('本页') }} {{ visibleUsers.length }} {{ $t('人') }}</span>
          </div>
          <p class="hint">{{ $t('状态由服务端过滤；角色筛选仅作用于当前页。') }}</p>
          <p class="hint">{{ $t('平台用户、代理、客户、下游统一在此管理；主体类型筛选仅作用于当前页。') }}</p>

          <div v-if="isSuperAdmin" class="login-lock-panel">
            <div class="detail-title">{{ $t('临时登录锁定') }}</div>
            <p class="hint">{{ $t('超级管理员可以查看因登录失败被暂时锁定的账户，并立即解除锁定。') }}</p>
            <p class="hint">
              {{ $t('临时锁定的来源 IP 在「登录与注册」的登录锁定页查看和解除。') }}
              <el-button link type="primary" @click="$router.push('/access?tab=locks')">{{ $t('打开登录锁定') }}</el-button>
            </p>
            <div v-if="loginLockError" class="small">{{ $t('加载失败') }}：{{ loginLockError }}</div>
            <div v-else-if="!loginLocks.length" class="small muted">{{ $t('当前没有临时锁定的账户') }}</div>
            <el-table v-if="!loginLockError && loginLocks.length" :data="loginLocks" stripe size="small" style="margin-top: 8px">
              <el-table-column prop="username" :label="$t('用户名')" min-width="140" />
              <el-table-column prop="failed_login_attempts" :label="$t('登录失败次数')" width="120" />
              <el-table-column :label="$t('临时登录锁定至')" min-width="180">
                <template #default="{ row }">{{ fmt(row.locked_until) }}</template>
              </el-table-column>
              <el-table-column :label="$t('操作')" width="120">
                <template #default="{ row }">
                  <el-button link type="primary" size="small" :loading="unlockingId === row.id" @click="unlockLogin(row)">{{ $t('解除锁定') }}</el-button>
                </template>
              </el-table-column>
            </el-table>
            <div class="detail-title" style="margin-top: 12px">{{ $t('临时锁定的来源 IP') }}</div>
            <div v-if="!loginLockError && !loginLockIPs.length" class="small muted">{{ $t('当前没有临时锁定的来源 IP') }}</div>
            <el-table v-if="!loginLockError && loginLockIPs.length" :data="loginLockIPs" stripe size="small" style="margin-top: 8px">
              <el-table-column prop="ip" :label="$t('来源 IP')" min-width="140" />
              <el-table-column prop="failed_login_attempts" :label="$t('登录失败次数')" width="120" />
              <el-table-column :label="$t('临时登录锁定至')" min-width="180">
                <template #default="{ row }">{{ fmt(row.locked_until) }}</template>
              </el-table-column>
              <el-table-column :label="$t('操作')" width="120">
                <template #default="{ row }">
                  <el-button link type="primary" size="small" :loading="unlockingId === row.ip" @click="unlockLoginIP(row)">{{ $t('解除锁定') }}</el-button>
                </template>
              </el-table-column>
            </el-table>
          </div>

          <div v-if="bulkResult" class="bulk-result">
            <span>{{ $t('批量操作结果：成功 {p0} 人，失败 {p1} 人', { p0: bulkResult.ok, p1: bulkResult.fail }) }}</span>
            <span v-if="bulkResult.failures.length" class="small">：{{ bulkResult.failures.join(', ') }}</span>
            <el-button link size="small" @click="bulkResult = null">{{ $t('知道了') }}</el-button>
          </div>

          <div v-if="selectedUsers.length && canManage" class="bulk-bar">
            <span>{{ $t('已选 {p0} 人', { p0: selectedUsers.length }) }}</span>
            <el-select v-model="bulkRole" size="small" style="width: 150px">
              <el-option v-for="r in roleOptions" :key="r.name" :label="roleLabel(r)" :value="r.name" />
            </el-select>
            <el-button size="small" type="primary" :loading="bulking" @click="bulkAssign(false)">{{ $t('批量分配角色') }}</el-button>
            <el-button size="small" type="danger" :loading="bulking" @click="bulkAssign(true)">{{ $t('批量移除角色') }}</el-button>
            <el-button size="small" @click="clearSelection">{{ $t('清空选择') }}</el-button>
          </div>

          <el-skeleton v-if="loading && !loaded" :rows="5" animated class="table-skeleton" />

          <div v-else-if="userError" class="state-block">
            <p>{{ $t('加载失败') }}：{{ userError }}</p>
            <p v-if="userRequestId" class="small">{{ $t('关联 ID') }}：{{ userRequestId }}</p>
            <el-button size="small" @click="reloadUsers">{{ $t('重试') }}</el-button>
          </div>

          <template v-else>
            <el-table
              ref="userTableRef"
              v-loading="loading && loaded"
              :data="visibleUsers"
              stripe
              style="margin-top: 12px"
              @selection-change="onSelectionChange"
            >
              <el-table-column v-if="canManage" type="selection" width="46" :selectable="isSelectable" />
              <el-table-column prop="username" :label="$t('用户名')" min-width="170">
                <template #default="{ row }">
                  <span class="user-name">{{ row.display_name || row.username }}</span>
                  <span v-if="row.display_name" class="small muted name-sub">{{ row.username }}</span>
                  <el-tag v-if="row.id === auth.user?.user_id" size="small" type="primary" effect="light" class="me-tag">{{ $t('我') }}</el-tag>
                </template>
              </el-table-column>
              <el-table-column :label="$t('主体类型')" width="120">
                <template #default="{ row }">
                  <el-tag size="small" effect="plain">{{ subjectLabel(row.subject_type) }}</el-tag>
                </template>
              </el-table-column>
              <el-table-column :label="$t('角色')" width="180">
                <template #default="{ row }">
                  <template v-if="rolesOf(row.id).length">
                    <el-tag
                      v-for="r in rolesOf(row.id)" :key="r" size="small"
                      :type="roleTagType(r)" class="clickable-tag role-tag"
                      :title="canManage ? $t('编辑角色') : ''"
                      @click="canManage && openBind(row)"
                    >{{ roleLabel(r) }}</el-tag>
                  </template>
                  <span v-else class="muted small">{{ $t('未分配') }}</span>
                </template>
              </el-table-column>
              <el-table-column :label="$t('状态')" width="140">
                <template #default="{ row }">
                  <el-tag size="small" :type="statusTagType(row.status)" effect="light">{{ statusLabel(row.status) }}</el-tag>
                  <el-tag v-if="row.login_locked" size="small" type="warning" effect="light" class="me-tag">{{ $t('临时锁定') }}</el-tag>
                </template>
              </el-table-column>
              <el-table-column :label="$t('创建时间')" width="180">
                <template #default="{ row }">{{ fmt(row.created_at) }}</template>
              </el-table-column>
              <el-table-column :label="$t('操作')" width="210" fixed="right">
                <template #default="{ row }">
                  <el-button link type="primary" size="small" @click="openDetail(row)">{{ $t('详情与设置') }}</el-button>
                  <template v-if="canManage && row.id !== auth.user?.user_id">
                    <el-button link type="primary" size="small" @click="openBind(row)">{{ $t('分配角色') }}</el-button>
                    <el-button v-if="rolesOf(row.id).length" link type="danger" size="small" @click="unbind(row)">{{ $t('移除角色') }}</el-button>
                  </template>
                </template>
              </el-table-column>
            </el-table>

            <div v-if="!loading && !visibleUsers.length" class="state-block">
              <el-icon size="42" style="color: var(--border-strong)"><User /></el-icon>
              <p>{{ hasFilters ? $t('没有匹配的用户') : $t('暂无用户') }}</p>
              <el-button v-if="hasFilters" size="small" @click="clearFilters">{{ $t('清除筛选') }}</el-button>
              <el-button v-else-if="canManage" size="small" type="primary" @click="openCreate">{{ $t('新增用户') }}</el-button>
            </div>

            <div class="pager" v-if="userHasPrev || userHasNext">
              <el-button :disabled="!userHasPrev || loading" @click="goUserPrev">{{ $t('上一页') }}</el-button>
              <el-button :disabled="!userHasNext || loading" @click="goUserNext">{{ $t('下一页') }}</el-button>
            </div>
          </template>
        </div>
      </el-tab-pane>

      <el-tab-pane :label="$t('注册审核')" name="registrations">
        <div class="card">
          <div class="filter-row">
            <el-input v-model="regQuery" :placeholder="$t('搜索申请用户名')" clearable style="width: 200px" @clear="reloadRegs" @keyup.enter="reloadRegs" />
            <el-select v-model="regStatus" style="width: 150px" @change="reloadRegs">
              <el-option :label="$t('待审核')" value="pending" />
              <el-option :label="$t('已通过')" value="approved" />
              <el-option :label="$t('已驳回')" value="rejected" />
              <el-option :label="$t('全部')" value="" />
            </el-select>
            <el-button @click="reloadRegs"><el-icon><Search /></el-icon>{{ $t('查询') }}</el-button>
            <el-button link type="primary" @click="$router.push('/access?tab=registrations')">{{ $t('在登录与注册中处理') }}</el-button>
            <span class="small muted filter-count">{{ $t('本页') }} {{ registrations.length }} {{ $t('条') }}</span>
          </div>
          <el-table v-loading="loading" :data="registrations" stripe style="margin-top: 12px">
            <el-table-column prop="username" :label="$t('申请用户名')" min-width="140" />
            <el-table-column prop="email" :label="$t('邮箱')" min-width="160" show-overflow-tooltip />
            <el-table-column prop="submitted_ip" :label="$t('来源 IP')" min-width="130" />
            <el-table-column prop="review_note" :label="$t('审批备注')" min-width="140" show-overflow-tooltip />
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
                  <el-button v-if="canApproveReg" link type="success" size="small" @click="approve(row)">{{ $t('通过') }}</el-button>
                  <el-button v-if="canApproveReg" link type="danger" size="small" @click="openReject(row)">{{ $t('驳回') }}</el-button>
                </template>
                <span v-else class="muted small">{{ $t('已处理') }}</span>
              </template>
            </el-table-column>
          </el-table>
          <div v-if="!loading && !registrations.length" class="state-block">
            <el-icon size="42" style="color: var(--border-strong)"><Stamp /></el-icon>
            <p>{{ $t('暂无注册申请') }}</p>
          </div>
          <div class="pager" v-if="regHasPrev || regHasNext">
            <el-button :disabled="!regHasPrev || loading" @click="goRegPrev">{{ $t('上一页') }}</el-button>
            <el-button :disabled="!regHasNext || loading" @click="goRegNext">{{ $t('下一页') }}</el-button>
          </div>
        </div>
      </el-tab-pane>
    </el-tabs>

    <!-- 新增用户：可同时指定初始角色 -->
    <el-dialog v-model="createVisible" :title="$t('新增用户')" width="460px" :close-on-click-modal="false">
      <el-form label-position="top">
        <el-form-item :label="$t('用户名')">
          <el-input v-model="createForm.username" :placeholder="$t('3-128 字符，小写字母/数字/._-')" maxlength="128" />
        </el-form-item>
        <el-form-item :label="$t('初始密码')">
          <el-input v-model="createForm.password" type="password" show-password :placeholder="$t('至少 8 个字符')" />
        </el-form-item>
        <el-form-item :label="$t('显示名')">
          <el-input v-model="createForm.display_name" maxlength="128" />
        </el-form-item>
        <el-form-item :label="$t('邮箱')">
          <el-input v-model="createForm.email" maxlength="254" />
        </el-form-item>
        <el-form-item :label="$t('初始角色')">
          <el-select v-model="createForm.role" clearable :placeholder="$t('暂不分配')" style="width: 100%">
            <el-option v-for="r in roleOptions" :key="r.name" :label="roleLabel(r)" :value="r.name" />
          </el-select>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="createVisible = false">{{ $t('取消') }}</el-button>
        <el-button type="primary" :loading="creating" @click="create">{{ $t('创建') }}</el-button>
      </template>
    </el-dialog>

    <!-- 分配角色：整组替换，走事务接口 -->
    <el-dialog v-model="bindVisible" :title="$t('分配角色')" width="440px" :close-on-click-modal="false">
      <el-form label-position="top">
        <el-form-item :label="$t('用户')">
          <el-input :model-value="bindUsername" disabled />
        </el-form-item>
        <el-form-item :label="$t('角色')">
          <el-select v-model="bindRoles" multiple style="width: 100%" :placeholder="$t('可多选')">
            <el-option v-for="r in roleOptions" :key="r.name" :label="roleLabel(r)" :value="r.name" />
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

    <!-- 用户详情与设置：所有可修改字段都在这里体现 -->
    <el-drawer v-model="detailVisible" :title="$t('用户详情与设置')" size="480px">
      <div v-if="detailUser" v-loading="detailLoading">
        <div class="detail-meta">
          <div class="detail-row"><span>{{ $t('用户名') }}</span><b>{{ detailUser.username }}</b></div>
          <div class="detail-row"><span>{{ $t('用户 ID') }}</span><code>{{ detailUser.id }}</code></div>
          <el-button size="small" @click="copyId(detailUser.id)">{{ $t('复制') }}</el-button>
          <div class="detail-row"><span>{{ $t('创建时间') }}</span><span>{{ fmt(detailUser.created_at) }}</span></div>
          <div class="detail-row"><span>{{ $t('最后更新') }}</span><span>{{ fmt(detailUser.updated_at) }}</span></div>
          <div class="detail-row"><span>{{ $t('最后登录') }}</span><span>{{ fmt(detailUser.last_login_at) || '—' }}</span></div>
          <div class="detail-row"><span>{{ $t('密码修改时间') }}</span><span>{{ fmt(detailUser.password_changed_at) || '—' }}</span></div>
          <div class="detail-row"><span>{{ $t('登录失败次数') }}</span><span>{{ detailUser.failed_login_attempts ?? 0 }}</span></div>
          <div v-if="detailLoginLocked" class="detail-row"><span>{{ $t('临时登录锁定至') }}</span><span>{{ fmt(detailLockedUntil) }}</span></div>
          <div class="detail-row"><span>{{ $t('租户 ID') }}</span><code>{{ auth.tenantId || '—' }}</code></div>
        </div>

        <div class="detail-section">
          <div class="detail-title">{{ $t('可修改设置') }}</div>
          <el-form label-position="top" class="settings-form">
            <el-form-item :label="$t('显示名')"><el-input v-model="detailForm.display_name" maxlength="128" /></el-form-item>
            <el-form-item :label="$t('邮箱')"><el-input v-model="detailForm.email" maxlength="254" /></el-form-item>
            <el-form-item :label="$t('电话')"><el-input v-model="detailForm.phone" maxlength="32" /></el-form-item>
            <div class="form-grid">
              <el-form-item :label="$t('语言')"><el-input v-model="detailForm.locale" maxlength="35" /></el-form-item>
              <el-form-item :label="$t('时区')"><el-input v-model="detailForm.timezone" maxlength="64" /></el-form-item>
            </div>
            <el-form-item :label="$t('备注')">
              <el-input v-model="detailForm.notes" type="textarea" :rows="2" maxlength="2000" show-word-limit />
            </el-form-item>
            <div class="form-grid">
              <el-form-item :label="$t('状态')">
                <el-tag size="small" :type="statusTagType(detailForm.status)" effect="light">{{ statusLabel(detailForm.status) }}</el-tag>
                <p class="hint">{{ $t('账户状态请在下方生命周期面板操作，不能在资料设置中直接修改。') }}</p>
              </el-form-item>
              <el-form-item :label="$t('下次登录须改密')"><el-switch v-model="detailForm.must_change_password" /></el-form-item>
            </div>
            <el-form-item :label="$t('角色')">
              <el-select v-model="detailForm.roles" multiple style="width: 100%">
                <el-option v-for="r in roleOptions" :key="r.name" :label="roleLabel(r)" :value="r.name" />
              </el-select>
            </el-form-item>
            <div class="detail-actions">
              <el-button type="primary" :loading="detailSaving" @click="saveDetail">{{ $t('保存设置') }}</el-button>
              <el-button @click="openReset">{{ $t('重置密码') }}</el-button>
              <el-button @click="goAudit">{{ $t('查看全部审计') }}</el-button>
            </div>
          </el-form>
        </div>

        <div class="detail-section">
          <div class="detail-title">{{ $t('用户扩展设置') }}</div>
          <UserExtensionSettings v-if="detailUser" :user-id="detailUser.id" />
        </div>

        <div class="detail-section">
          <UserLifecyclePanel
            v-if="detailUser"
            :user-id="detailUser.id"
            :can-unlock-login="isSuperAdmin"
            @changed="onLifecycleChanged"
            @unlocked="onLoginUnlocked"
          />
        </div>

        <div class="detail-section">
          <div class="detail-title">{{ $t('活动记录') }}</div>
          <p class="small muted">{{ $t('来自审计日志，与设置变更在同一数据库事务内写入。') }}</p>
          <div v-if="activityError" class="small">{{ $t('加载失败') }}：{{ activityError }}</div>
          <div v-else-if="!activities.length" class="small muted">{{ $t('暂无变更记录') }}</div>
          <div v-else class="activity-list">
            <div v-for="a in activities" :key="a.id" class="activity-row">
              <span class="small muted">{{ fmt(a.created_at) }}</span>
              <span>{{ a.action }}</span>
              <span class="small muted">{{ a.actor_username || '—' }}</span>
            </div>
          </div>
        </div>
      </div>
    </el-drawer>

    <el-dialog v-model="resetVisible" :title="$t('重置密码')" width="420px" :close-on-click-modal="false">
      <el-form label-position="top">
        <el-form-item :label="$t('新密码')">
          <el-input v-model="resetPassword" type="password" show-password :placeholder="$t('至少 8 个字符')" />
        </el-form-item>
        <p class="hint">{{ $t('重置后该用户的登录失败计数与锁定状态会一并清除。') }}</p>
      </el-form>
      <template #footer>
        <el-button @click="resetVisible = false">{{ $t('取消') }}</el-button>
        <el-button type="primary" :loading="resetting" @click="submitReset">{{ $t('确定') }}</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup>
import { ref, reactive, computed, onMounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Search, Plus, Refresh, User, Stamp } from '@element-plus/icons-vue'
import { t } from '../i18n'
import api from '../utils/request'
import notify from '../utils/notify'
import { formatDateTime } from '../utils/datetime'
import { useAuthStore } from '../stores/auth'
import { ROLES, ROLE_SOURCE } from '../config/permission-catalog'
import UserExtensionSettings from '../components/UserExtensionSettings.vue'
import UserLifecyclePanel from '../components/UserLifecyclePanel.vue'

const VIEW_STORAGE_KEY = 'aggrelay_users_view'
const auth = useAuthStore()
const route = useRoute()
const router = useRouter()
const canManage = computed(() => auth.can('/api/v1/users', 'POST'))
const isSuperAdmin = computed(() => (auth.roles || []).includes('admin'))
const loginLocks = ref([])
const loginLockIPs = ref([])
const loginLockError = ref('')
const unlockingId = ref('')
const detailLockedUntil = ref('')
const detailLoginLocked = computed(() => {
  if (!detailLockedUntil.value) return false
  return new Date(detailLockedUntil.value).getTime() > Date.now()
})
const canApproveReg = computed(() => auth.can('/api/v1/registrations', 'POST'))

const activeTab = ref(route.query.tab === 'registrations' ? 'registrations' : 'users')
const userQuery = ref(String(route.query.q || ''))
const roleFilter = ref(String(route.query.role || ''))
const statusFilter = ref(String(route.query.status || ''))
const subjectFilter = ref(String(route.query.subject_type || ''))
const loading = ref(false)
const loaded = ref(false)
const userError = ref('')
const userRequestId = ref('')

const users = ref([])
const userNextCursor = ref('')
const userPageCursors = ref([''])
const rolesMap = ref({})
const roleOptions = ref(ROLES.map((name) => ({ name, display_name: '' })))
const subjectTypes = ref([])
const selectedUsers = ref([])
const userTableRef = ref(null)
const bulkRole = ref('customer')
const bulking = ref(false)
const bulkResult = ref(null)

const registrations = ref([])
const regStatus = ref('pending')
const regQuery = ref('')
const regNextCursor = ref('')
const regPageCursors = ref([''])

const createVisible = ref(false)
const creating = ref(false)
const createForm = reactive({ username: '', password: '', display_name: '', email: '', role: '' })
const bindVisible = ref(false)
const binding = ref(false)
const bindUserId = ref('')
const bindUsername = ref('')
const bindRoles = ref([])
const rejectVisible = ref(false)
const rejecting = ref(false)
const rejectId = ref('')
const rejectNote = ref('')

const detailVisible = ref(false)
const detailUser = ref(null)
const detailLoading = ref(false)
const detailSaving = ref(false)
const detailForm = reactive({
  display_name: '', email: '', phone: '', locale: 'zh-CN', timezone: 'UTC',
  notes: '', status: 'active', must_change_password: false, roles: []
})
const activities = ref([])
const activityError = ref('')
const resetVisible = ref(false)
const resetting = ref(false)
const resetPassword = ref('')

const userHasPrev = computed(() => userPageCursors.value.length > 1)
const userHasNext = computed(() => !!userNextCursor.value)
const regHasPrev = computed(() => regPageCursors.value.length > 1)
const regHasNext = computed(() => !!regNextCursor.value)
const hasFilters = computed(() => !!(userQuery.value.trim() || roleFilter.value ||
  statusFilter.value || subjectFilter.value))
const visibleUsers = computed(() => users.value.filter((user) => {
  // 主体类型与角色筛选都只作用于当前页；状态由服务端过滤并纳入游标指纹。
  if (subjectFilter.value && (user.subject_type || 'platform') !== subjectFilter.value) return false
  if (!roleFilter.value) return true
  const current = rolesOf(user.id)
  if (roleFilter.value === '__none__') return current.length === 0
  return current.includes(roleFilter.value)
}))

function fmt(value) { return formatDateTime(value) }
function rolesOf(id) { return rolesMap.value[id] || [] }
function roleLabel(value) {
  const name = typeof value === 'string' ? value : value.name
  const label = typeof value === 'string' ? '' : value.display_name
  if (label) return label
  return {
    admin: t('超级管理员'), manager: t('管理员'), finance: t('财务'),
    operations: t('营运'), operator: t('操作员'), agent: t('代理'), customer: t('客户'),
    member: t('成员'), viewer: t('只读')
  }[name] || name
}
function roleTagType(value) {
  return {
    admin: 'danger', manager: 'warning', finance: 'success', operations: 'success',
    operator: 'primary', agent: 'info', customer: 'info', member: 'primary', viewer: 'info'
  }[value] || 'info'
}
function statusLabel(value) {
  return {
    active: t('正常'), pending: t('待激活'), frozen: t('冻结'),
    disabled: t('停用'), closing: t('注销中'), closed: t('已注销'), locked: t('锁定')
  }[value] || value
}
function statusTagType(value) {
  return {
    active: 'success', pending: 'info', frozen: 'warning',
    disabled: 'danger', closing: 'warning', closed: 'info', locked: 'warning'
  }[value] || 'info'
}
function onLifecycleChanged(account) {
  if (!detailUser.value || !account) return
  detailUser.value = { ...detailUser.value, status: account.status }
  detailForm.status = account.status
  detailLockedUntil.value = account.locked_until || ''
  reloadUsers()
  loadLoginLocks()
}
function onLoginUnlocked() {
  detailLockedUntil.value = ''
  if (detailUser.value) detailUser.value = { ...detailUser.value, failed_login_attempts: 0 }
  reloadUsers()
  loadLoginLocks()
}
async function loadLoginLocks() {
  if (!isSuperAdmin.value) {
    loginLocks.value = []
    loginLockIPs.value = []
    return
  }
  loginLockError.value = ''
  try {
    const res = await api.get('/api/v1/users/login-locks')
    loginLocks.value = res.items || []
    loginLockIPs.value = res.ips || []
  } catch (err) {
    loginLocks.value = []
    loginLockIPs.value = []
    loginLockError.value = err?.classified?.message || err?.message || t('操作失败')
  }
}
async function unlockLogin(row) {
  const ok = await notify.confirm(
    t('确认解除 {p0} 的临时登录锁定？', { p0: row.username }),
    t('操作确认')
  )
  if (!ok) return
  unlockingId.value = row.id
  try {
    await api.post(`/api/v1/users/${row.id}/login-unlock`, {})
    notify.success(t('已解除临时登录锁定'))
    await loadLoginLocks()
    await reloadUsers()
  } catch {
    // request.js 已统一提示
  } finally {
    unlockingId.value = ''
  }
}
async function unlockLoginIP(row) {
  const ok = await notify.confirm(
    t('确认解除来源 {p0} 的临时登录锁定？', { p0: row.ip }),
    t('操作确认')
  )
  if (!ok) return
  unlockingId.value = row.ip
  try {
    await api.post('/api/v1/users/login-ip-unlock', { ip: row.ip })
    notify.success(t('已解除临时登录锁定'))
    await loadLoginLocks()
  } catch {
    // request.js 已统一提示
  } finally {
    unlockingId.value = ''
  }
}
function subjectLabel(value) {
  const found = subjectTypes.value.find((item) => item.name === value)
  return found ? t(found.label) : (value || t('平台用户'))
}
function regLabel(value) { return { pending: t('待审核'), approved: t('已通过'), rejected: t('已驳回') }[value] || value }
function regTagType(value) { return { pending: 'warning', approved: 'success', rejected: 'danger' }[value] || 'info' }

/** 筛选写入 URL：可分享、可刷新恢复；状态交给服务端，角色仅作用于当前页。 */
function syncUrl() {
  const query = { ...route.query }
  const setValue = (name, value) => { if (value) query[name] = value; else delete query[name] }
  setValue('tab', activeTab.value === 'users' ? '' : activeTab.value)
  setValue('q', userQuery.value.trim())
  setValue('role', roleFilter.value)
  setValue('status', statusFilter.value)
  setValue('subject_type', subjectFilter.value)
  router.replace({ query })
}

async function loadUsers(cursor) {
  loading.value = true
  userError.value = ''
  userRequestId.value = ''
  try {
    const params = { limit: 20 }
    if (cursor) params.cursor = cursor
    if (userQuery.value.trim()) params.q = userQuery.value.trim()
    if (statusFilter.value) params.status = statusFilter.value
    const res = await api.get('/api/v1/users', { params })
    users.value = res.items || []
    userNextCursor.value = res.next_cursor || ''
    loaded.value = true
  } catch (err) {
    users.value = []
    userNextCursor.value = ''
    userError.value = err?.classified?.message || err?.message || t('操作失败')
    userRequestId.value = err?.requestId || ''
  } finally { loading.value = false }
}

function reloadUsers() {
  userPageCursors.value = ['']
  syncUrl()
  loadUsers('')
}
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

async function loadRoleOptions() {
  try {
    const res = await api.get(ROLE_SOURCE)
    const items = (res.items || []).filter((r) => r.enabled)
    if (items.length) roleOptions.value = items
  } catch { /* 保留内置角色降级 */ }
  try {
    const catalog = await api.get('/api/v1/user-extensions/catalog')
    subjectTypes.value = catalog.subject_types || []
  } catch { /* 保留空目录降级为原始类型值 */ }
}

/** /authz/roles 返回多条绑定，聚合为数组，支持一个用户拥有多个角色。 */
async function loadRoles() {
  try {
    const res = await api.get('/api/v1/authz/roles')
    const map = {}
    for (const binding of res.items || []) {
      if (!map[binding.user_id]) map[binding.user_id] = []
      if (!map[binding.user_id].includes(binding.role)) map[binding.user_id].push(binding.role)
    }
    rolesMap.value = map
  } catch { rolesMap.value = {} }
}

async function loadRegs(cursor) {
  loading.value = true
  try {
    const params = { limit: 20 }
    if (cursor) params.cursor = cursor
    if (regStatus.value) params.status = regStatus.value
    if (regQuery.value.trim()) params.q = regQuery.value.trim()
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
  if (activeTab.value === 'users') { reloadUsers(); loadLoginLocks(); loadRoles(); loadRoleOptions() }
  else reloadRegs()
}
function onTabChange() { syncUrl(); loadCurrent() }
function onFilterChange() { syncUrl(); reloadUsers() }
function clearFilters() {
  userQuery.value = ''
  roleFilter.value = ''
  statusFilter.value = ''
  subjectFilter.value = ''
  reloadUsers()
}
function saveView() {
  localStorage.setItem(VIEW_STORAGE_KEY, JSON.stringify({
    q: userQuery.value, role: roleFilter.value, status: statusFilter.value,
    subject_type: subjectFilter.value, tab: activeTab.value
  }))
  notify.success(t('已保存视图'))
}
function restoreView() {
  let saved = null
  try { saved = JSON.parse(localStorage.getItem(VIEW_STORAGE_KEY) || 'null') } catch { saved = null }
  if (!saved) { notify.warning(t('没有已保存的视图')); return }
  userQuery.value = saved.q || ''
  roleFilter.value = saved.role || ''
  statusFilter.value = saved.status || ''
  subjectFilter.value = saved.subject_type || ''
  activeTab.value = saved.tab || 'users'
  syncUrl()
  loadCurrent()
}

function isSelectable(row) { return row.id !== auth.user?.user_id }
function onSelectionChange(rows) { selectedUsers.value = rows }
function clearSelection() {
  userTableRef.value?.clearSelection?.()
  selectedUsers.value = []
}

/** 每个用户一次事务化整组替换；跨用户仍是多次请求，界面逐项汇总，不声称全局事务。 */
async function bulkAssign(remove) {
  const targets = selectedUsers.value.filter((user) => isSelectable(user))
  if (!targets.length) { notify.warning(t('请选择至少一个用户')); return }
  const confirmed = remove
    ? await notify.confirm(t('确认移除所选 {p0} 位用户的角色？', { p0: targets.length }), t('批量移除角色'), { type: 'warning' })
    : await notify.confirm(t('确认把所选 {p0} 位用户的角色设为 {p1}？', { p0: targets.length, p1: bulkRole.value }), t('批量分配角色'), { type: 'warning' })
  if (!confirmed) return
  bulking.value = true
  let ok = 0
  const failures = []
  for (const user of targets) {
    const roles = remove ? [] : [bulkRole.value]
    try {
      await api.put(`/api/v1/users/${user.id}/roles`, { roles })
      ok++
    } catch { failures.push(user.username) }
  }
  bulking.value = false
  bulkResult.value = { ok, fail: failures.length, failures }
  const summary = t('批量操作结果：成功 {p0} 人，失败 {p1} 人', { p0: ok, p1: failures.length })
  if (failures.length) notify.warning(summary)
  else notify.success(summary)
  await loadRoles()
}

async function openDetail(row) {
  detailUser.value = row
  detailLockedUntil.value = row.locked_until || ''
  detailVisible.value = true
  detailLoading.value = true
  activityError.value = ''
  try {
    const detail = await api.get(`/api/v1/users/${row.id}`)
    detailUser.value = { ...row, ...detail }
    Object.assign(detailForm, {
      display_name: detail.display_name || '', email: detail.email || '', phone: detail.phone || '',
      locale: detail.locale || 'zh-CN', timezone: detail.timezone || 'UTC', notes: detail.notes || '',
      status: detail.status || row.status || 'active',
      must_change_password: !!detail.must_change_password,
      roles: Array.isArray(detail.roles) ? [...detail.roles] : rolesOf(row.id)
    })
  } catch (err) {
    activityError.value = err?.classified?.message || err?.message || t('操作失败')
    Object.assign(detailForm, {
      display_name: '', email: '', phone: '', locale: 'zh-CN', timezone: 'UTC', notes: '',
      status: row.status || 'active', must_change_password: false, roles: rolesOf(row.id)
    })
  } finally { detailLoading.value = false }
  await loadActivities(row.id)
}

async function loadActivities(userID) {
  try {
    const res = await api.get('/api/v1/audit-logs', {
      params: { target_type: 'user', target_id: userID, limit: 20 }
    })
    activities.value = res.items || []
  } catch {
    activities.value = []
    activityError.value = t('审计日志暂不可用')
  }
}

function userSettingsPayload() {
  return {
    display_name: detailForm.display_name.trim(),
    email: detailForm.email.trim(),
    phone: detailForm.phone.trim(),
    locale: detailForm.locale.trim() || 'zh-CN',
    timezone: detailForm.timezone.trim() || 'UTC',
    notes: detailForm.notes.trim(),
    status: detailForm.status,
    must_change_password: detailForm.must_change_password,
    roles: [...detailForm.roles]
  }
}

async function saveDetail() {
  if (!detailUser.value) return
  detailSaving.value = true
  try {
    const updated = await api.put(`/api/v1/users/${detailUser.value.id}`, userSettingsPayload())
    detailUser.value = { ...detailUser.value, ...updated }
    notify.success(t('用户设置已保存'))
    await Promise.all([loadRoles(), loadActivities(detailUser.value.id)])
    reloadUsers()
  } catch {
    // request.js 已统一提示；设置表单保留当前输入便于重试
  } finally { detailSaving.value = false }
}

function openReset() { resetPassword.value = ''; resetVisible.value = true }
async function submitReset() {
  if (resetPassword.value.length < 8) { notify.warning(t('初始密码至少 8 个字符')); return }
  if (!detailUser.value) return
  resetting.value = true
  try {
    await api.post(`/api/v1/users/${detailUser.value.id}/password`, { password: resetPassword.value })
    notify.success(t('密码已重置'))
    resetVisible.value = false
    await loadActivities(detailUser.value.id)
  } catch {
    // request.js 已统一提示
  } finally { resetting.value = false }
}

function goAudit() {
  if (!detailUser.value) return
  router.push({ path: '/audit', query: { target_type: 'user', target_id: detailUser.value.id } })
}
async function copyId(id) {
  try {
    await navigator.clipboard.writeText(id)
    notify.success(t('已复制'))
  } catch { notify.warning(t('操作失败')) }
}

function openCreate() {
  Object.assign(createForm, { username: '', password: '', display_name: '', email: '', role: '' })
  createVisible.value = true
}
async function create() {
  const username = createForm.username.trim()
  if (!username) { notify.warning(t('请填写用户名')); return }
  if (!/^[a-z0-9._-]{3,128}$/.test(username)) { notify.warning(t('用户名仅支持小写字母、数字、点、下划线、连字符，长度 3-128')); return }
  if (createForm.password.length < 8) { notify.warning(t('初始密码至少 8 个字符')); return }
  creating.value = true
  try {
    await api.post('/api/v1/users', {
      username,
      password: createForm.password,
      display_name: createForm.display_name.trim(),
      email: createForm.email.trim(),
      roles: createForm.role ? [createForm.role] : []
    })
    notify.success(t('用户「{p0}」已创建', { p0: username }))
    createVisible.value = false
    reloadUsers()
    await loadRoles()
  } catch {
    // request.js already surfaced the error; keep the dialog open for retry.
  } finally { creating.value = false }
}

function openBind(row) {
  bindUserId.value = row.id
  bindUsername.value = row.username
  bindRoles.value = [...rolesOf(row.id)]
  bindVisible.value = true
}
async function submitBind() {
  binding.value = true
  try {
    await api.put(`/api/v1/users/${bindUserId.value}/roles`, { roles: bindRoles.value })
    notify.success(t('已为「{p0}」设置 {p1} 个角色', { p0: bindUsername.value, p1: bindRoles.value.length }))
    bindVisible.value = false
    loadRoles()
  } catch {
    // request.js already surfaced the error; keep the dialog open for retry.
  } finally { binding.value = false }
}
async function unbind(row) {
  if (!rolesOf(row.id).length) return
  const ok = await notify.confirm(t('移除「{p0}」的全部角色？移除后该用户将失去对应权限。', { p0: row.username }), t('移除角色'), { type: 'warning' })
  if (!ok) return
  try {
    await api.put(`/api/v1/users/${row.id}/roles`, { roles: [] })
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
  } catch {
    // request.js already surfaced the error; keep the dialog open for retry.
  } finally { rejecting.value = false }
}

onMounted(() => { reloadUsers(); loadLoginLocks(); loadRoles(); loadRoleOptions(); reloadRegs() })
</script>

<style scoped>
.page-head { display: flex; justify-content: space-between; align-items: flex-start; margin-bottom: 4px; }
.head-actions { display: flex; gap: 8px; }
.card { padding: 16px; }
.filter-row { display: flex; flex-wrap: wrap; gap: 10px; align-items: center; }
.filter-count { margin-left: auto; }
.hint { margin: 10px 0 2px; color: var(--fg-muted); font-size: 12px; }
.login-lock-panel { margin-top: 12px; padding: 10px 12px; border: 1px solid var(--border); border-radius: 6px; }
.bulk-bar, .bulk-result {
  display: flex; flex-wrap: wrap; gap: 8px; align-items: center;
  margin-top: 12px; padding: 8px 10px; border: 1px solid var(--border);
  border-radius: 6px; background: var(--bg-muted); font-size: 13px;
}
.bulk-result { background: var(--primary-soft); }
.table-skeleton { margin-top: 14px; }
.user-name { font-weight: 500; }
.name-sub { margin-left: 8px; }
.me-tag { margin-left: 8px; }
.role-tag { margin-right: 4px; }
.clickable-tag { cursor: pointer; }
.state-block { padding: 46px 0; text-align: center; color: var(--fg-muted); }
.state-block p { margin: 10px 0; }
.pager { display: flex; justify-content: flex-end; gap: 8px; margin-top: 16px; }
.detail-meta { display: flex; flex-direction: column; gap: 10px; }
.detail-row { display: flex; justify-content: space-between; gap: 12px; font-size: 13px; }
.detail-row span:first-child { color: var(--fg-muted); }
.detail-row code { word-break: break-all; user-select: text; }
.detail-section { margin-top: 18px; padding-top: 16px; border-top: 1px solid var(--border); }
.detail-title { font-size: 13px; font-weight: 600; margin-bottom: 10px; }
.settings-form { margin-top: 6px; }
.form-grid { display: flex; gap: 14px; flex-wrap: wrap; }
.form-grid > * { flex: 1; min-width: 160px; }
.detail-actions { display: flex; flex-wrap: wrap; gap: 8px; margin-top: 4px; }
.activity-list { margin-top: 10px; max-height: 220px; overflow-y: auto; }
.activity-row { display: flex; gap: 10px; padding: 6px 0; border-bottom: 1px solid var(--border); font-size: 12px; }
</style>
