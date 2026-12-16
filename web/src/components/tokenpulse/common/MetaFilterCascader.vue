<template>
  <!-- 没有分面就无从筛起：整颗控件隐藏，不留空壳占行。 -->
  <el-cascader
    v-if="options.length"
    :model-value="paths"
    :options="options"
    :props="{ multiple: true, collapseTags: true, collapseTagsTooltip: true }"
    size="small"
    class="meta-cascader"
    placeholder="按属性筛选（engine / gpu …）"
    clearable
    @update:model-value="onChange"
  />
</template>

<script setup lang="ts">
// 属性（meta）筛选级联：键→值两级，候选来自 /api/meta/facets 的服务端聚合
// （含计数），不在客户端另算。绑定全局唯一的 ui.metaFilters——结果侧栏和
// 对比页共用同一份筛选状态与同一次服务端重拉（useRunsData 的 watch），
// 两个入口改的是同一个东西，不会出现"侧栏筛了对比页没筛"的分叉。
import { computed } from 'vue'
import { useTokenPulseStore } from '../store'

const store = useTokenPulseStore()

/** 级联选项：键 → 值（带计数）。 */
const options = computed(() =>
  store.metaFacets.keys.map((k) => ({
    value: k.key,
    label: k.key,
    children: k.values.map((v) => ({ value: v.value, label: `${v.value}（${v.count}）` })),
  })),
)

/** ui.metaFilters（{key,value}[]）↔ 级联的双向桥：级联要的是路径数组。 */
const paths = computed(() =>
  (store.ui.metaFilters || []).map((f: { key: string; value: string }) => [f.key, f.value]),
)

function onChange(paths: any) {
  store.ui.metaFilters = (paths || []).map((p: any[]) => ({ key: p[0], value: p[1] }))
}
</script>
