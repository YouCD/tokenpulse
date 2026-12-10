// Provider CRUD: create / update / delete providers, load their model lists,
// and translate backend errors into user-friendly Chinese messages.
// Extracted from App.vue so the shell only wires views together.
import { ElMessage, ElMessageBox } from 'element-plus'
import { useTokenPulseStore, type Provider } from '../store'

export function useProviders() {
  const store = useTokenPulseStore()

  /** Translates transport / HTTP errors into actionable Chinese hints. */
  function friendlyError(error: any, baseUrl: string): string {
    if (error.name === 'AbortError') return '已中止'

    const msg = String(error.message || error)
    if (/Failed to fetch|NetworkError|Load failed/i.test(msg)) {
      return `网络 / CORS 失败：无法连接 ${baseUrl || '服务端'}。请确认服务已启动并允许跨域`
    }
    if (/401|Unauthorized/i.test(msg)) return '鉴权失败 (401)：请检查 API Key'
    if (/404/.test(msg)) return '接口不存在 (404)：请确认 Base URL 以 /v1 结尾'
    if (/429/.test(msg)) return '请求被限流 (429)：请稍后重试或降低并发'

    return msg
  }

  /** Saves the dialog's provider: PUT when editing, POST when adding.
   *  The backend uses Go-style keys (Name/Kind/BaseURL/APIKey) and generates
   *  ProviderID server-side, so the response carries it back. */
  async function handleProviderSave(provider: any, shouldLoadModels: boolean) {
    // Captured up front: closeProviderDialog() nulls editingProvider, and the
    // original code read it *after* closing — so the success toast could never
    // say 已更新. Capture the intent before the dialog closes.
    const editing = store.editingProvider
    const wasEditing = !!editing
    try {
      if (editing) {
        // Edit mode: update existing provider via API
        const response = await fetch(`/api/providers/${editing.id}`, {
          method: 'PUT',
          headers: {
            'Content-Type': 'application/json',
          },
          body: JSON.stringify({
            Name: provider.name,
            Kind: provider.kind,
            BaseURL: provider.baseUrl,
            APIKey: provider.apiKey,
          }),
        })

        if (!response.ok) {
          const error = await response.json()
          throw new Error(error.error || '更新供应商失败')
        }

        // Update local state via store
        const providerIndex = store.providers.findIndex((p) => p.id === editing.id)
        if (providerIndex !== -1) {
          store.providers[providerIndex] = {
            ...store.providers[providerIndex],
            name: provider.name,
            kind: provider.kind,
            baseUrl: provider.baseUrl,
            apiKey: provider.apiKey,
          }
        }
        store.closeProviderDialog()
      } else {
        // Add mode: create new provider via API.
        const response = await fetch('/api/providers', {
          method: 'POST',
          headers: {
            'Content-Type': 'application/json',
          },
          body: JSON.stringify({
            Name: provider.name,
            Kind: provider.kind,
            BaseURL: provider.baseUrl,
            APIKey: provider.apiKey,
          }),
        })

        if (!response.ok) {
          const error = await response.json()
          throw new Error(error.error || '创建供应商失败')
        }

        const createdProvider = await response.json()

        // Add to local state via store
        const newProvider: Provider = {
          id: createdProvider.ProviderID,
          name: createdProvider.Name,
          kind: createdProvider.Kind as 'sim' | 'openai',
          baseUrl: createdProvider.BaseURL,
          apiKey: createdProvider.APIKey,
          models: [],
          status: 'idle',
          err: '',
          loadedAt: 0,
        }
        store.providers.push(newProvider)

        if (shouldLoadModels) {
          // Automatically load models for the new provider
          await loadModels(newProvider.id)
        }

        store.closeProviderDialog()
      }

      ElMessage.success(wasEditing ? '供应商已更新' : '供应商已添加')
    } catch (error: any) {
      ElMessage.error(error.message || '操作失败')
    }
  }

  /** Opens the dialog pre-filled with the provider to edit. */
  function editProvider(providerId: string) {
    const provider = store.providers.find((p) => p.id === providerId)
    if (!provider) return
    store.openProviderDialog(provider)
  }

  function delProvider(providerId: string) {
    ElMessageBox.confirm('确定要删除这个服务商吗？', '确认删除', {
      confirmButtonText: '确定',
      cancelButtonText: '取消',
      type: 'warning',
    }).then(async () => {
      try {
        // Call backend API to delete provider
        const response = await fetch(`/api/providers/${providerId}`, {
          method: 'DELETE',
        })

        if (!response.ok) {
          const error = await response.json()
          throw new Error(error.error || '删除供应商失败')
        }

        // Remove from local state
        const index = store.providers.findIndex((p) => p.id === providerId)
        if (index > -1) {
          store.providers.splice(index, 1)
          ElMessage.success('服务商已删除')
        }
      } catch (error: any) {
        ElMessage.error(error.message || '删除失败')
      }
    })
  }

  /** Asks the backend to list a provider's models and stores them sorted. */
  async function loadModels(providerId: string) {
    const provider = store.providers.find((p) => p.id === providerId)
    if (!provider || provider.kind === 'sim') return

    provider.status = 'loading'

    try {
      // Call backend API to load models
      const response = await fetch(`/api/providers/${providerId}/models`, {
        method: 'POST',
      })

      if (!response.ok) {
        const error = await response.json()
        throw new Error(error.error || '加载模型失败')
      }

      const data = await response.json()
      const models = data.models || []

      if (!models.length) {
        throw new Error('返回模型列表为空')
      }

      // Update provider with models
      provider.models = models.sort()
      provider.status = 'ready'
      provider.loadedAt = Date.now()
      provider.err = ''

      ElMessage.success(`已加载 ${models.length} 个模型`)
    } catch (error: any) {
      provider.status = 'error'
      provider.err = friendlyError(error, provider.baseUrl)
      ElMessage.error(provider.err)
    }
  }

  return { handleProviderSave, editProvider, delProvider, loadModels, friendlyError }
}
