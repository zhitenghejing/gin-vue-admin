import js from '@eslint/js'
import pluginVue from 'eslint-plugin-vue'
import globals from 'globals'

export default [
  js.configs.recommended,
  ...pluginVue.configs['flat/essential'],
  {
    name: 'app/files-to-lint',
    files: ['**/*.{js,mjs,jsx,vue}'],
    languageOptions: {
      ecmaVersion: 'latest',
      sourceType: 'module',
      globals: globals.node
    },
    rules: {
      'vue/max-attributes-per-line': 0,
      'vue/no-v-model-argument': 0,
      'vue/multi-word-component-names': 'off',
      'no-lone-blocks': 'off',
      'no-extend-native': 'off',
      'no-unused-vars': ['error', { argsIgnorePattern: '^_' }]
    }
  },
  {
    name: 'app/transition-views',
    // 控制台路由由 <transition> 包裹，需要单一根节点。扫码上传是独立的客户端页面。
    files: ['src/view/**/*.vue', 'src/plugin/**/view/**/*.vue'],
    ignores: ['src/view/example/upload/scanUpload.vue'],
    rules: { 'vue/no-multiple-template-root': 'error' }
  },
  {
    name: 'app/files-to-ignore',
    ignores: ['**/dist/**', '**/build/*.js', '**/src/assets/**', '**/public/**']
  }
]
