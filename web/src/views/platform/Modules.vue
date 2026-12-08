<template>
  <div>
    <div class="page-head">
      <div>
        <h2 class="page-title">{{ $t('platformModules') }}</h2>
        <p class="page-subtitle">{{ $t('查看当前进程已编译模块与运行时启用状态；租户授权与生产版本管理将在后续版本开放。') }}</p>
      </div>
      <div class="head-actions">
        <el-button :loading="loading" @click="load">
          <el-icon><Refresh /></el-icon>{{ $t('刷新') }}
        </el-button>
      </div>
    </div>

    <div class="card" v-loading="loading">
      <div class="filter-row">
        <el-select v-model="enabledFilter" clearable :placeholder="$t('启用状态')" style="width: 160px">
          <el-option :label="$t('运行时已启用')" value="on" />
          <el-option :label="$t('运行时未启用')" value="off" />
        </el-select>
        <el-input v-model="query" clearable :placeholder="$t('搜索编码或名称')" style="width: 240px" />
        <span class="small muted filter-count">{{ $t('本页') }} {{ filtered.length }} / {{ items.length }} {{ $t('条') }}</span>
      </div>

      <div v-if="loadError" class="state-block">
        <p>{{ $t('加载失败') }}：{{ loadError }}</p>
        <el-button size="small" @click="load">{{ $t('重试') }}</el-button>
      </div>

      <template v-else>
        <el-table :data="filtered" stripe style="margin-top: 12px">
          <el-table-column prop="code" :label="$t('模块编码')" min-width="160" />
          <el-table-column prop="name" :label="$t('名称')" min-width="140" />
          <el-table-column prop="version" :label="$t('版本')" width="100" />
          <el-table-column :label="$t('依赖')" min-width="180">
            <template #default="{ row }">
              {{ (row.dependencies && row.dependencies.length) ? row.dependencies.join(', ') : '—' }}
            </template>
          </el-table-column>
          <el-table-column :label="$t('功能开关')" width="140">
            <template #default="{ row }">{{ row.feature_key || $t('核心（始终）') }}</template>
          </el-table-column>
          <el-table-column :label="$t('运行时')" width="110" align="center">
            <template #default="{ row }">
              <el-tag size="small" :type="row.runtime_enabled ? 'success' : 'info'" effect="light">
                {{ row.runtime_enabled ? $t('已启用') : $t('未启用') }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column prop="description" :label="$t('说明')" min-width="220" show-overflow-tooltip />
        </el-table>

        <div v-if="!loading && !filtered.length" class="state-block">
          <p>{{ $t('暂无模块') }}</p>
        </div>
      </template>
    </div>
  </div>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { Refresh } from '@element-plus/icons-vue'
import { t } from '../../i18n'
import api from '../../utils/request'

const loading = ref(false)
const loadError = ref('')
const items = ref([])
const query = ref('')
const enabledFilter = ref('')

const filtered = computed(() => {
  const q = query.value.trim().toLowerCase()
  return items.value.filter((row) => {
    if (enabledFilter.value === 'on' && !row.runtime_enabled) return false
    if (enabledFilter.value === 'off' && row.runtime_enabled) return false
    if (!q) return true
    return String(row.code || '').toLowerCase().includes(q)
      || String(row.name || '').toLowerCase().includes(q)
  })
})

async function load() {
  loading.value = true
  loadError.value = ''
  try {
    const res = await api.get('/api/v1/platform/modules')
    items.value = Array.isArray(res?.items) ? res.items : []
  } catch (err) {
    loadError.value = err?.message || t('加载失败')
    items.value = []
  } finally {
    loading.value = false
  }
}

onMounted(load)
</script>
