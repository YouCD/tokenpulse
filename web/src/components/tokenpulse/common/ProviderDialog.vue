<template>
  <el-dialog v-model="visible" :title="title" width="500px" class="provider-dialog">
    <el-form :model="form" label-position="top" size="default">
      <el-form-item label="名称" required>
        <el-input v-model="form.name" placeholder="例如：本地 vLLM · RTX 4090" clearable />
      </el-form-item>

      <el-form-item label="类型" required>
        <el-select v-model="form.kind" placeholder="选择接口类型" style="width: 100%">
          <el-option label="OpenAI 兼容" value="openai" />
          <el-option label="Anthropic Claude" value="anthropic" />
          <el-option label="Google Gemini" value="gemini" />
        </el-select>
      </el-form-item>

      <el-form-item label="Base URL" required>
        <el-input v-model="form.baseUrl" placeholder="http://127.0.0.1:8000/v1" clearable />
        <div class="helper-text">浏览器直连需服务端开启 CORS。</div>
      </el-form-item>

      <el-form-item label="API Key（可选，仅存本机）">
        <el-input
          v-model="form.apiKey"
          placeholder="sk-..."
          :type="showApiKey ? 'text' : 'password'"
        >
          <template #suffix>
            <el-icon
              class="password-eye"
              @click="showApiKey = !showApiKey"
              :class="{ 'is-active': showApiKey }"
            >
              <View v-if="!showApiKey" />
              <Hide v-else />
            </el-icon>
          </template>
        </el-input>
      </el-form-item>
    </el-form>

    <template #footer>
      <div class="dialog-footer">
        <el-button @click="handleCancel">取消</el-button>
        <el-button type="primary" @click="handleSave(true)">
          <el-icon><Check /></el-icon>
          保存
        </el-button>
      </div>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { ref, reactive, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { Check, View, Hide } from '@element-plus/icons-vue'
import type { Provider } from '../store'

interface ProviderForm {
  name: string
  kind: string
  baseUrl: string
  apiKey: string
}

const props = defineProps<{
  modelValue: boolean
  title?: string
  provider?: Provider | null
  providers?: Provider[] // 新增：现有供应商列表，用于去重检查
}>()

const emit = defineEmits<{
  'update:modelValue': [boolean]
  save: [provider: ProviderForm, loadModels: boolean]
}>()

const visible = ref(props.modelValue)
const showApiKey = ref(false)
const title = ref(props.title || '添加服务商')

const form = reactive<ProviderForm>({
  name: '',
  kind: 'openai',
  baseUrl: '',
  apiKey: '',
})

// Watch for external changes to modelValue
watch(
  () => props.modelValue,
  (val) => {
    visible.value = val
    if (val) {
      // Update title based on mode
      title.value = props.title || (props.provider ? '编辑服务商' : '添加服务商')

      // Reset form when dialog opens
      if (props.provider) {
        // Edit mode: pre-fill with provider data
        form.name = props.provider.name
        form.kind = props.provider.kind
        form.baseUrl = props.provider.baseUrl
        form.apiKey = props.provider.apiKey
      } else {
        // Add mode: reset to defaults
        form.name = ''
        form.kind = 'openai'
        form.baseUrl = ''
        form.apiKey = ''
      }
      showApiKey.value = false
    }
  },
)

// Watch for internal changes to visible
watch(visible, (val) => {
  emit('update:modelValue', val)
})

function handleCancel() {
  visible.value = false
}

function handleSave(loadModels: boolean) {
  // Validate required fields
  if (!form.name.trim()) {
    ElMessage.warning('请输入服务商名称')
    return
  }
  if (!form.baseUrl.trim()) {
    ElMessage.warning('请输入 Base URL')
    return
  }

  // Use Base URL as entered (no automatic completion)
  const baseUrl = form.baseUrl.trim()

  // Check for duplicate Base URL (except when editing the current provider)
  if (props.providers) {
    const duplicate = props.providers.find((p) => {
      // Skip the current provider being edited
      if (props.provider && p.id === props.provider.id) {
        return false
      }
      // Check if baseUrl matches exactly
      return p.baseUrl === baseUrl
    })

    if (duplicate) {
      ElMessage.error(`Base URL 已存在（${duplicate.name}），请勿重复添加`)
      return
    }
  }

  // Emit save event
  emit(
    'save',
    {
      name: form.name.trim(),
      kind: form.kind,
      baseUrl,
      apiKey: form.apiKey.trim(),
    },
    loadModels,
  )

  // Close dialog
  visible.value = false
}
</script>

<style scoped>
.helper-text {
  font-size: 11px;
  color: var(--faint);
  margin-top: 6px;
  line-height: 1.5;
}

.dialog-footer {
  display: flex;
  gap: 10px;
  justify-content: flex-end;
}

.dialog-footer .el-button {
  border-radius: 8px;
  font-weight: 500;
  transition: all 0.2s;
}

.dialog-footer .el-button:hover {
  transform: translateY(-1px);
}

.dialog-footer .el-button--primary {
  background: linear-gradient(135deg, var(--cyan), var(--blue));
  border: none;
  color: #041018;
  font-weight: 700;
}

.dialog-footer .el-button--primary:last-child {
  background: linear-gradient(135deg, var(--cyan), #4f8dff 60%, var(--magenta));
}

.dialog-footer .el-button .el-icon {
  margin-right: 6px;
}
</style>

<!--
  el-dialog teleports its panel to <body>, so Vue's scoped attribute never
  lands on .el-dialog. A scoped `.provider-dialog :deep(x)` compiles to
  `.provider-dialog[data-v-xxx] x`, which matches nothing — the rules were
  silently dead (the password eye rendered with the default text cursor,
  no hover colour, and none of the panel/input styling applied).
  .provider-dialog is unique to this dialog, so plain global rules are safe.
-->
<style>
.provider-dialog {
  background: var(--panel-grad);
  border: 1px solid var(--line);
  border-radius: var(--r);
}

.provider-dialog .el-dialog__header {
  background: transparent;
  border-bottom: 1px solid var(--line);
  padding: 16px 20px;
}

.provider-dialog .el-dialog__title {
  color: var(--ink);
  font-family: var(--disp);
  font-size: 16px;
  font-weight: 600;
}

.provider-dialog .el-dialog__body {
  padding: 20px;
  background: transparent;
}

.provider-dialog .el-form-item__label {
  color: var(--dim);
  font-family: var(--mono);
  font-size: 12px;
  letter-spacing: 0.05em;
}

.provider-dialog .el-input__wrapper {
  background: var(--inp-bg);
  border: 1px solid var(--line2);
  border-radius: 8px;
  box-shadow: none;
  transition: all 0.2s;
}

.provider-dialog .el-input__wrapper:hover {
  border-color: var(--cyan);
  box-shadow: 0 0 0 1px rgba(34, 211, 238, 0.1);
}

.provider-dialog .el-input__wrapper.is-focus {
  border-color: var(--cyan);
  box-shadow: 0 0 0 1px rgba(34, 211, 238, 0.3);
}

.provider-dialog .el-input__inner {
  color: var(--ink);
  font-family: var(--mono);
}

.provider-dialog .el-select .el-input__wrapper {
  background: var(--inp-bg);
}

/* Password eye icon styles */
.provider-dialog .password-eye {
  cursor: pointer;
  color: var(--faint);
  transition: color 0.2s ease;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 4px;
}

.provider-dialog .password-eye:hover {
  color: var(--cyan);
}

.provider-dialog .password-eye.is-active {
  color: var(--cyan);
}
</style>
