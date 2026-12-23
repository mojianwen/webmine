import js from '@eslint/js'
import vue from 'eslint-plugin-vue'
import tseslint from 'typescript-eslint'
import globals from 'globals'

/**
 * ESLint 9 扁平配置（M0-d：CI 第二道闸）。
 *
 * 取舍说明：
 *   - Vue 只开 `flat/essential`，不开 recommended/strongly-recommended。
 *     那两套里大量是格式类规则（max-attributes-per-line、html-indent 等），
 *     与 Tailwind 长 class 字符串天然打架，会淹没真正的问题。格式交给编辑器，CI 只拦"会出 bug 的"。
 *   - TS 用 typescript-eslint 的 recommended（非 type-checked），不引入 project service：
 *     type-aware 规则需要每个文件都进 tsconfig project，构建时间翻几倍，
 *     M0 阶段先用宽松档，业务模块铺开后再评估收紧。
 *   - 未定义变量检查（no-undef）对 TS 文件关闭：TS 编译器已经做这件事，
 *     开着只会对 `defineProps` 之类的宏误报。
 */
export default tseslint.config(
  {
    ignores: ['dist/**', 'node_modules/**', 'playwright-report/**', 'test-results/**', '*.config.ts', '*.config.js'],
  },

  js.configs.recommended,
  ...tseslint.configs.recommended,
  ...vue.configs['flat/essential'],

  {
    languageOptions: {
      ecmaVersion: 'latest',
      sourceType: 'module',
      globals: {
        ...globals.browser,
      },
    },
  },

  // .vue 文件：模板用 vue-eslint-parser，脚本块交给 ts 解析器
  {
    files: ['**/*.vue'],
    languageOptions: {
      parserOptions: {
        parser: tseslint.parser,
        extraFileExtensions: ['.vue'],
      },
    },
  },

  // 类型声明文件：`*.vue` 的 shim 就是 Vue 官方推荐写法，`any` 无法避免
  {
    files: ['**/*.d.ts'],
    rules: {
      '@typescript-eslint/no-explicit-any': 'off',
    },
  },

  // 项目约定（与后端 kernel/errs、路由守卫相关的几条硬规矩）
  {
    rules: {
      // 未使用变量：允许下划线前缀显式表达"故意不用"
      '@typescript-eslint/no-unused-vars': [
        'error',
        { argsIgnorePattern: '^_', varsIgnorePattern: '^_' },
      ],
      // 空接口/空对象类型在骨架页里用作占位是有意的
      '@typescript-eslint/no-empty-object-type': 'off',
      // 组件名多单词：单文件页面按设计编号命名（如 LoginPage），不强制
      'vue/multi-word-component-names': 'off',
      // console 只允许 warn/error（调试用 log 不许进主干）
      'no-console': ['error', { allow: ['warn', 'error'] }],
      eqeqeq: ['error', 'always'],
      'no-var': 'error',
      'prefer-const': 'error',
    },
  },

  // 测试文件放宽
  {
    files: ['**/*.test.ts'],
    rules: {
      '@typescript-eslint/no-explicit-any': 'off',
      '@typescript-eslint/no-non-null-assertion': 'off',
      'no-console': 'off',
    },
  },
)
