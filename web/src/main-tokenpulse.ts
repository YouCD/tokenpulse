import { createApp } from 'vue'
import { createPinia } from 'pinia'
import ElementPlus from 'element-plus'
import zhCn from 'element-plus/es/locale/lang/zh-cn'
import 'element-plus/dist/index.css'
import './main.css'
import { router } from './router'
import { currentTheme } from './theme'
import TokenPulseApp from './components/tokenpulse/App.vue'

// Apply the saved/system theme before first paint (avoids a dark flash).
document.documentElement.dataset.theme = currentTheme()

const app = createApp(TokenPulseApp)
const pinia = createPinia()
app.use(pinia)
// Without a locale Element Plus falls back to its English strings, so the
// select placeholder renders as "Select" and el-table's empty state as
// "No Data". zh-cn fixes every built-in string in one place.
app.use(ElementPlus, { locale: zhCn })
app.use(router)
app.mount('#app')
