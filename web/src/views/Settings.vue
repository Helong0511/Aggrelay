<template>
  <div>
    <div class="page-head">
      <div>
        <h2 class="page-title">{{ $t('系统设置') }}</h2>
        <p class="page-subtitle">{{ $t('普通运行参数可在此修改；数据库密码、JWT 与支付密钥等敏感配置仅通过环境变量管理，不会在此展示。') }}</p>
      </div>
      <div class="head-actions">
        <el-button @click="load" :loading="loading"><el-icon><Refresh /></el-icon>{{ $t('刷新') }}</el-button>
      </div>
    </div>

    <div class="card" v-loading="loading">
      <div v-if="loadError" class="state-block">
        <p>{{ $t('加载失败') }}：{{ loadError }}</p>
        <el-button size="small" @click="load">{{ $t('重试') }}</el-button>
      </div>
      <template v-else>
        <el-table :data="items" stripe>
          <el-table-column prop="key" :label="$t('配置键')" min-width="180">
            <template #default="{ row }"><code>{{ row.key }}</code></template>
          </el-table-column>
          <el-table-column prop="value" :label="$t('配置值')" min-width="200" />
          <el-table-column prop="value_type" :label="$t('类型')" width="100" />
          <el-table-column prop="description" :label="$t('说明')" min-width="200" show-overflow-tooltip />
          <el-table-column :label="$t('操作')" width="100" fixed="right">
            <template #default="{ row }">
              <el-button
                v-permission="{ object: '/api/v1/system/settings', action: 'PUT' }"
                link type="primary" @click="openEdit(row)"
              >{{ $t('编辑') }}</el-button>
            </template>
          </el-table-column>
        </el-table>
      </template>
    </div>

    <el-dialog v-model="dialogVisible" :title="$t('编辑系统设置')" width="480px" destroy-on-close>
      <el-form label-width="100px">
        <el-form-item :label="$t('配置键')"><code>{{ editing.key }}</code></el-form-item>
        <el-form-item :label="$t('配置值')">
          <el-input v-model="editing.value" type="textarea" :rows="3" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="dialogVisible = false">{{ $t('取消') }}</el-button>
        <el-button type="primary" :loading="saving" @click="save">{{ $t('保存') }}</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup>
import { onMounted, reactive, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { Refresh } from '@element-plus/icons-vue'
import api from '../utils/request'
import { t } from '../i18n'

const loading = ref(false)
const saving = ref(false)
const loadError = ref('')
const items = ref([])
const dialogVisible = ref(false)
const editing = reactive({ key: '', value: '', value_type: 'string', description: '' })

async function load() {
  loading.value = true
  loadError.value = ''
  try {
    const res = await api.get('/api/v1/system/settings')
    items.value = Array.isArray(res?.items) ? res.items : []
  } catch (e) {
    loadError.value = e?.message || t('加载失败')
  } finally {
    loading.value = false
  }
}

function openEdit(row) {
  editing.key = row.key
  editing.value = row.value
  editing.value_type = row.value_type
  editing.description = row.description
  dialogVisible.value = true
}

async function save() {
  saving.value = true
  try {
    await api.put('/api/v1/system/settings', {
      key: editing.key,
      value: editing.value,
      value_type: editing.value_type,
      description: editing.description
    })
    ElMessage.success(t('已保存'))
    dialogVisible.value = false
    await load()
  } catch (e) {
    ElMessage.error(e?.message || t('保存失败'))
  } finally {
    saving.value = false
  }
}

onMounted(load)
</script>
