<template>
  <div>
    <div class="page-head">
      <div>
        <h2 class="page-title">{{ $t('开放 API') }}</h2>
        <p class="page-subtitle">{{ $t('固定路由 + 已注册处理器；可配置启用、过期、API Key、HMAC 与 IP 白名单。测试接口不得触发真实支付。') }}</p>
      </div>
      <div class="head-actions">
        <el-button @click="load" :loading="loading"><el-icon><Refresh /></el-icon>{{ $t('刷新') }}</el-button>
        <el-button
          v-permission="{ object: '/api/v1/open-api/endpoints', action: 'POST' }"
          type="primary" @click="openCreate"
        >{{ $t('新建') }}</el-button>
      </div>
    </div>

    <div class="card" v-loading="loading">
      <el-table :data="items" stripe>
        <el-table-column prop="endpoint_key" :label="$t('接口标识')" min-width="140">
          <template #default="{ row }"><code>{{ row.endpoint_key }}</code></template>
        </el-table-column>
        <el-table-column prop="name" :label="$t('名称')" min-width="120" />
        <el-table-column prop="method" :label="$t('方法')" width="90" />
        <el-table-column prop="auth_type" :label="$t('认证')" width="100" />
        <el-table-column prop="handler_key" :label="$t('处理器')" min-width="140" />
        <el-table-column :label="$t('状态')" width="90" align="center">
          <template #default="{ row }">
            <el-tag size="small" :type="row.enabled ? 'success' : 'info'">{{ row.enabled ? $t('启用') : $t('停用') }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column :label="$t('操作')" width="220" fixed="right">
          <template #default="{ row }">
            <el-button
              v-permission="{ object: '/api/v1/open-api/endpoints', action: 'POST' }"
              link type="primary" @click="issueKey(row)"
            >{{ $t('签发密钥') }}</el-button>
            <el-button
              v-permission="{ object: '/api/v1/open-api/endpoints', action: 'DELETE' }"
              link type="danger" @click="remove(row)"
            >{{ $t('删除') }}</el-button>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <el-dialog v-model="dialogVisible" :title="$t('新建开放 API')" width="520px" destroy-on-close>
      <el-form label-width="110px">
        <el-form-item :label="$t('接口标识')"><el-input v-model="form.endpoint_key" placeholder="echo-demo" /></el-form-item>
        <el-form-item :label="$t('名称')"><el-input v-model="form.name" /></el-form-item>
        <el-form-item :label="$t('方法')">
          <el-select v-model="form.method" style="width: 100%">
            <el-option v-for="m in ['GET','POST','PUT','DELETE']" :key="m" :label="m" :value="m" />
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('认证')">
          <el-select v-model="form.auth_type" style="width: 100%">
            <el-option label="api_key" value="api_key" />
            <el-option label="hmac" value="hmac" />
            <el-option label="none" value="none" />
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('处理器')">
          <el-select v-model="form.handler_key" filterable allow-create default-first-option style="width: 100%">
            <el-option v-for="h in builtinHandlers" :key="h" :label="h" :value="h" />
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('启用')">
          <el-switch v-model="form.enabled" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="dialogVisible = false">{{ $t('取消') }}</el-button>
        <el-button type="primary" :loading="saving" @click="create">{{ $t('创建') }}</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup>
import { onMounted, reactive, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Refresh } from '@element-plus/icons-vue'
import api from '../utils/request'
import { t } from '../i18n'

const loading = ref(false)
const saving = ref(false)
const items = ref([])
const dialogVisible = ref(false)
// 与进程内 openHandlers 白名单对齐；派生业务 Handler 仍可 allow-create 填入。
const builtinHandlers = ['system.echo', 'system.ping', 'system.version']
const form = reactive({
  endpoint_key: '',
  name: '',
  method: 'POST',
  auth_type: 'api_key',
  handler_key: 'system.echo',
  rate_limit_per_minute: 60,
  enabled: false,
  ip_allowlist: '',
  description: ''
})

async function load() {
  loading.value = true
  try {
    const res = await api.get('/api/v1/open-api/endpoints')
    items.value = Array.isArray(res?.items) ? res.items : []
  } catch (e) {
    ElMessage.error(e?.message || t('加载失败'))
  } finally {
    loading.value = false
  }
}

function openCreate() {
  form.endpoint_key = ''
  form.name = ''
  form.method = 'POST'
  form.auth_type = 'api_key'
  form.handler_key = 'system.echo'
  form.enabled = false
  dialogVisible.value = true
}

async function create() {
  saving.value = true
  try {
    await api.post('/api/v1/open-api/endpoints', { ...form })
    ElMessage.success(t('已创建'))
    dialogVisible.value = false
    await load()
  } catch (e) {
    ElMessage.error(e?.message || t('创建失败'))
  } finally {
    saving.value = false
  }
}

async function issueKey(row) {
  try {
    const res = await api.post(`/api/v1/open-api/endpoints/${encodeURIComponent(row.endpoint_key)}/keys`)
    await ElMessageBox.alert(
      [
        t('密钥仅显示一次'),
        `key_id: ${res.key_id}`,
        `secret: ${res.secret}`,
      ].join('\n'),
      t('签发密钥'),
      { confirmButtonText: t('确定') },
    )
  } catch (e) {
    ElMessage.error(e?.message || t('签发失败'))
  }
}

async function remove(row) {
  try {
    await ElMessageBox.confirm(t('确认删除该开放 API？'), t('危险操作确认'), { type: 'warning' })
    await api.delete(`/api/v1/open-api/endpoints/${encodeURIComponent(row.endpoint_key)}`)
    ElMessage.success(t('已删除'))
    await load()
  } catch (e) {
    if (e === 'cancel' || e === 'close') return
    ElMessage.error(e?.message || t('删除失败'))
  }
}

onMounted(load)
</script>
