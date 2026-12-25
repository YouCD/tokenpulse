<template>
  <!-- Group manager dialog -->
  <el-dialog v-model="show" title="分组管理" width="440px" append-to-body>
    <div class="gm-new">
      <el-input
        v-model="newGroupName"
        size="small"
        placeholder="新分组名称，如：量化对比 / vLLM 基线"
        @keyup.enter="createGroup"
      />
      <el-button size="small" type="primary" @click="createGroup">创建</el-button>
    </div>
    <div v-if="!store.groups.length" class="dim gm-empty">暂无分组 — 先创建一个</div>
    <div v-for="g in store.groups" :key="g.id" class="gm-row">
      <template v-if="editingGroupId === g.id">
        <el-input v-model="editingName" size="small" @keyup.enter="saveRename(g.id)" />
        <el-button size="small" type="primary" text @click="saveRename(g.id)"> 保存 </el-button>
        <el-button size="small" text @click="editingGroupId = null"> 取消 </el-button>
      </template>
      <template v-else>
        <b class="gm-name">{{ g.name }}</b>
        <span class="dim mono">{{ g.runIds.length }} 组</span>
        <el-tooltip content="重命名" placement="top">
          <el-button size="small" text @click="startRename(g.id, g.name)">
            <el-icon><Edit /></el-icon>
          </el-button>
        </el-tooltip>
      </template>
      <el-tooltip content="删除分组" placement="top">
        <el-button size="small" type="danger" text @click="store.deleteGroup(g.id)">
          <el-icon><Delete /></el-icon>
        </el-button>
      </el-tooltip>
    </div>
    <template #footer>
      <span class="dim" style="font-size: 11px"> 分组只归类数据组引用，删除分组不会删除数据 </span>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { Delete, Edit } from '@element-plus/icons-vue'
import { useTokenPulseStore } from '../store'

const show = defineModel<boolean>({ required: true })
const store = useTokenPulseStore()

const newGroupName = ref('')

const editingGroupId = ref<string | null>(null)
const editingName = ref('')
function startRename(id: string, name: string) {
  editingGroupId.value = id
  editingName.value = name
}
async function saveRename(id: string) {
  const name = editingName.value.trim()
  if (name) await store.renameGroup(id, name)
  editingGroupId.value = null
}

async function createGroup() {
  const name = newGroupName.value.trim()
  if (!name) return
  await store.createGroup(name)
  newGroupName.value = ''
}
</script>
