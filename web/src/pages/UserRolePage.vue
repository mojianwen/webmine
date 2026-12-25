<script setup lang="ts">
/**
 * 用户与角色（PG-16 / API-007~016）
 *
 * 这一页解决的是"系统里谁能干什么"：
 *   - 账号：建人、改资料、启停、重置密码、分配角色；
 *   - 矿山授权：这个人能进哪几个矿（数据权限的唯一来源，BR-13）；
 *   - 角色权限：六个内置角色各自能在哪些能力包上读/写/审批。
 *
 * 三条不能让步的口径：
 *   1. **角色权限按"能力包 × 档位"呈现**，不摊成 62 个权限码复选框。
 *      现场的问题是"测量主管能不能改块段"，不是"res:block:update 有没有勾"。
 *      需要精调时再展开明细，明细里就是原始码——精度不丢，只是不默认糊在脸上。
 *   2. **保存前不猜**。后端算好的档位（packages）直接显示，前端不重复推导：
 *      两边各算一遍，改一处忘一处的那天，界面显示的权限就和实际生效的不一样了。
 *   3. **角色变更会踢人下线**（token_version+1）。这是设计 10.4.1 的要求——
 *      降权必须立刻生效。所以保存成功后要提示"该用户需重新登录"，
 *      否则管理员会以为保存失败（对方还能用旧页面）。
 */
import { computed, onMounted, reactive, ref } from 'vue'
import {
  KeyRound,
  Save,
  Search,
  ShieldCheck,
  UserCog,
  UserPlus,
  Users,
} from 'lucide-vue-next'
import { Badge, Button, EmptyState, Input, PageSection, toast } from '@mo/components'
import {
  addMemberApi,
  createUserApi,
  listMinesApi,
  listRolesApi,
  listUsersApi,
  removeMemberApi,
  setRolePermissionsApi,
  setUserRolesApi,
  updateUserApi,
  type AdminRole,
  type AdminUser,
  type MineOption,
  type PkgMeta,
  type PkgView,
} from '../api/admin'
import { presentError, toastText, type PresentedError } from '../lib/apiError'

const tab = ref<'users' | 'roles'>('users')
const loading = ref(false)
const saving = ref(false)
const pageError = ref<PresentedError | null>(null)

// ---------------------------------------------------------------- 账号

const users = ref<AdminUser[]>([])
const total = ref(0)
const page = ref(1)
const size = 20
const keyword = ref('')
const roleFilter = ref('')
const onlyActive = ref(false)

/** 选中/正在编辑的用户 id；null 表示未选，0 表示新建。 */
const selectedId = ref<number | null>(null)
const mode = ref<'view' | 'create'>('view')

const form = reactive({
  username: '',
  displayName: '',
  password: '',
  phone: '',
  email: '',
  isActive: true,
  roleIds: [] as number[],
  mineIds: [] as number[],
  version: 0,
  mustChangePassword: false,
})

// ---------------------------------------------------------------- 角色

const roles = ref<AdminRole[]>([])
const pkgMetas = ref<PkgMeta[]>([])
const roleId = ref<number | null>(null)
/** 正在编辑的权限码（保存前的草稿）。 */
const draftPerms = ref<string[]>([])
const permDirty = ref(false)

const mines = ref<MineOption[]>([])

const selectedUser = computed(() => users.value.find((u) => u.id === selectedId.value) ?? null)
const selectedRole = computed(() => roles.value.find((r) => r.id === roleId.value) ?? null)
const totalPages = computed(() => Math.max(1, Math.ceil(total.value / size)))

/** 档位中文与配色：一眼能分出"能改"和"只能看"。 */
const levelText: Record<string, string> = {
  C: '可编辑',
  R: '只读',
  A: '可审批',
  none: '无权限',
}
const levelClass: Record<string, string> = {
  C: 'bg-emerald-100 text-emerald-800 dark:bg-emerald-950 dark:text-emerald-300',
  R: 'bg-sky-100 text-sky-800 dark:bg-sky-950 dark:text-sky-300',
  A: 'bg-amber-100 text-amber-800 dark:bg-amber-950 dark:text-amber-300',
  none: 'bg-muted text-muted-foreground',
}

function err(e: unknown, fallback: string) {
  pageError.value = presentError(e, fallback)
  toast({ variant: 'error', title: toastText(pageError.value) })
}

// ---------------------------------------------------------------- 载入

async function loadUsers() {
  loading.value = true
  pageError.value = null
  try {
    const res = await listUsersApi({
      keyword: keyword.value.trim(),
      roleCode: roleFilter.value,
      activeOnly: onlyActive.value,
      page: page.value,
      size,
    })
    users.value = res.items
    total.value = res.total
    // 选中的用户被筛掉时清空右侧：留着它会让界面显示"正在编辑一个列表里不存在的人"
    if (selectedId.value && !res.items.some((u) => u.id === selectedId.value)) {
      selectedId.value = null
      mode.value = 'view'
    }
  } catch (e) {
    err(e, '读取用户列表失败')
  } finally {
    loading.value = false
  }
}

async function loadRoles() {
  try {
    const res = await listRolesApi()
    roles.value = res.items
    pkgMetas.value = res.packages
    if (roleId.value === null && res.items.length) pickRole(res.items[0])
  } catch (e) {
    err(e, '读取角色失败')
  }
}

async function loadMines() {
  try {
    const res = await listMinesApi()
    mines.value = res.items
  } catch (e) {
    err(e, '读取矿山列表失败')
  }
}

onMounted(async () => {
  await Promise.all([loadUsers(), loadRoles(), loadMines()])
})

// ---------------------------------------------------------------- 账号编辑

function fillForm(u: AdminUser) {
  form.username = u.username
  form.displayName = u.displayName
  form.password = ''
  form.phone = u.phone ?? ''
  form.email = u.email ?? ''
  form.isActive = u.isActive
  form.roleIds = u.roles.map((r) => r.id)
  form.mineIds = u.mines.map((m) => m.id)
  form.version = u.version
  form.mustChangePassword = u.mustChangePassword
}

function selectUser(u: AdminUser) {
  selectedId.value = u.id
  mode.value = 'view'
  fillForm(u)
}

function startCreate() {
  selectedId.value = 0
  mode.value = 'create'
  form.username = ''
  form.displayName = ''
  form.password = ''
  form.phone = ''
  form.email = ''
  form.isActive = true
  form.roleIds = []
  form.mineIds = []
  form.version = 0
  form.mustChangePassword = true
}

function toggleRole(id: number) {
  const i = form.roleIds.indexOf(id)
  if (i >= 0) form.roleIds.splice(i, 1)
  else form.roleIds.push(id)
}

function toggleMine(id: number) {
  const i = form.mineIds.indexOf(id)
  if (i >= 0) form.mineIds.splice(i, 1)
  else form.mineIds.push(id)
}

const sameSet = (a: number[], b: number[]) =>
  a.length === b.length && [...a].sort().join(',') === [...b].sort().join(',')

async function saveUser() {
  if (mode.value === 'create') return createUser()
  const u = selectedUser.value
  if (!u) return
  saving.value = true
  pageError.value = null
  try {
    // 三件事分别判定、分别提交：
    // 合成一个大请求的话，后端得同时管「资料/角色/授权」三套校验，
    // 出现一半成功时前端不知道该刷新什么。
    const patch: Record<string, unknown> = { version: u.version }
    let dirty = false
    if (form.displayName.trim() !== u.displayName) {
      if (!form.displayName.trim()) throw new Error('姓名不能为空')
      patch.displayName = form.displayName.trim()
      dirty = true
    }
    if ((form.phone.trim() || null) !== u.phone) {
      patch.phone = form.phone.trim() || null
      dirty = true
    }
    if ((form.email.trim() || null) !== u.email) {
      patch.email = form.email.trim() || null
      dirty = true
    }
    if (form.isActive !== u.isActive) {
      patch.isActive = form.isActive
      dirty = true
    }
    let note = ''
    if (dirty) {
      await updateUserApi(u.id, patch as never)
    }

    if (!sameSet(form.roleIds, u.roles.map((r) => r.id))) {
      await setUserRolesApi(u.id, form.roleIds)
      note = '角色已变更，该用户需重新登录后新权限才生效'
    }

    // 矿山授权：新增的调授权、去掉的调撤销。逐个来而不是"先全撤再全授"——
    // 全撤会有一瞬间这个人进不去任何矿，正在干活的人会被踢出来。
    const cur = new Set(u.mines.map((m) => m.id))
    const next = new Set(form.mineIds)
    let mineChanged = false
    for (const id of next) {
      if (!cur.has(id)) {
        await addMemberApi(id, { userId: u.id })
        mineChanged = true
      }
    }
    for (const id of cur) {
      if (!next.has(id)) {
        await removeMemberApi(id, u.id)
        mineChanged = true
      }
    }
    if (mineChanged && !note) note = '矿山授权已更新，该用户重新登录后生效'

    if (!dirty && !note) {
      toast({ variant: 'default', title: '没有需要保存的修改' })
      return
    }
    toast({ variant: 'default', title: note || '已保存' })
    await loadUsers()
    const fresh = users.value.find((x) => x.id === u.id)
    if (fresh) fillForm(fresh)
  } catch (e) {
    err(e, '保存失败')
  } finally {
    saving.value = false
  }
}

async function createUser() {
  if (!form.username.trim() || !form.displayName.trim()) {
    toast({ variant: 'error', title: '用户名与姓名都不能为空' })
    return
  }
  if (form.password.length < 10) {
    // 与后端 passwordMinLen 一致：前端先挡一下，省一次往返
    toast({ variant: 'error', title: '初始密码至少 10 位' })
    return
  }
  saving.value = true
  pageError.value = null
  try {
    const created = await createUserApi({
      username: form.username.trim(),
      displayName: form.displayName.trim(),
      password: form.password,
      phone: form.phone.trim() || null,
      email: form.email.trim() || null,
      roleIds: form.roleIds,
      mineIds: form.mineIds,
    })
    toast({
      variant: 'default',
      title: `已创建「${created.displayName}」，初始密码需首次登录后修改`,
    })
    mode.value = 'view'
    await loadUsers()
    // 新建的人可能不在当前页（按 id 倒序没有、按关键字过滤也可能挡住），
    // 所以补进列表头部再选中，避免右侧显示"请选择用户"让人以为没建成功（PG-51 踩过）。
    if (!users.value.some((u) => u.id === created.id)) {
      users.value = [created, ...users.value]
    }
    selectUser(users.value.find((u) => u.id === created.id) ?? created)
  } catch (e) {
    err(e, '创建用户失败')
  } finally {
    saving.value = false
  }
}

async function resetPassword() {
  const u = selectedUser.value
  if (!u) return
  if (form.password.length < 10) {
    toast({ variant: 'error', title: '新密码至少 10 位' })
    return
  }
  saving.value = true
  try {
    await updateUserApi(u.id, { newPassword: form.password, version: u.version })
    form.password = ''
    toast({ variant: 'default', title: '密码已重置，该用户所有会话已失效' })
    await loadUsers()
    const fresh = users.value.find((x) => x.id === u.id)
    if (fresh) fillForm(fresh)
  } catch (e) {
    err(e, '重置密码失败')
  } finally {
    saving.value = false
  }
}

// ---------------------------------------------------------------- 角色权限

function pickRole(r: AdminRole) {
  roleId.value = r.id
  draftPerms.value = [...r.permissions]
  permDirty.value = false
}

function has(code: string) {
  return draftPerms.value.includes(code)
}

function togglePerm(code: string) {
  const i = draftPerms.value.indexOf(code)
  if (i >= 0) draftPerms.value.splice(i, 1)
  else draftPerms.value.push(code)
  permDirty.value = true
}

/** 整包操作：按码后缀批量增删（不看档位推导，避免与后端两套逻辑）。 */
function bulk(pkg: PkgView, kind: 'read' | 'edit' | 'clear') {
  const keep = draftPerms.value.filter((c) => !pkg.codes.includes(c))
  let add: string[] = []
  if (kind === 'read') {
    add = pkg.codes.filter((c) => c.endsWith(':read'))
  } else if (kind === 'edit') {
    // 「可编辑」= 该包所有非审批、非导出码（导出是跨档位特权，单独勾）
    add = pkg.codes.filter((c) => !c.endsWith(':approve') && !c.endsWith(':export'))
  }
  draftPerms.value = [...keep, ...add]
  permDirty.value = true
}

async function savePerms() {
  const r = selectedRole.value
  if (!r) return
  saving.value = true
  pageError.value = null
  try {
    const updated = await setRolePermissionsApi(r.id, draftPerms.value)
    const i = roles.value.findIndex((x) => x.id === updated.id)
    if (i >= 0) roles.value[i] = updated
    roleId.value = updated.id
    draftPerms.value = [...updated.permissions]
    permDirty.value = false
    toast({
      variant: 'default',
      title: `「${updated.name}」权限已更新，相关用户需重新登录后生效`,
    })
  } catch (e) {
    err(e, '保存权限失败')
  } finally {
    saving.value = false
  }
}

function onSearch() {
  page.value = 1
  void loadUsers()
}

function goPage(p: number) {
  if (p < 1 || p > totalPages.value) return
  page.value = p
  void loadUsers()
}
</script>

<template>
  <PageSection title="用户与角色" description="账号、角色与矿山授权关系的维护入口。" fill>
    <!-- 页签 -->
    <div class="mb-4 flex items-center gap-2 border-b pb-2">
      <Button
        variant="ghost"
        size="sm"
        :class="tab === 'users' ? 'bg-primary/10 text-primary' : ''"
        data-test="tab-users"
        @click="tab = 'users'"
      >
        <Users class="mr-1 h-4 w-4" />账号
      </Button>
      <Button
        variant="ghost"
        size="sm"
        :class="tab === 'roles' ? 'bg-primary/10 text-primary' : ''"
        data-test="tab-roles"
        @click="tab = 'roles'"
      >
        <ShieldCheck class="mr-1 h-4 w-4" />角色权限
      </Button>
    </div>

    <div
      v-if="pageError"
      class="mb-3 rounded-md border border-destructive/40 bg-destructive/5 px-3 py-2 text-sm text-destructive"
      data-test="page-error"
    >
      {{ pageError.hint?.title ?? '操作失败' }}：{{ pageError.message }}
    </div>

    <!-- ============ 账号 ============ -->
    <div v-if="tab === 'users'" class="grid gap-4 lg:grid-cols-12">
      <!-- 左：筛选 + 列表 -->
      <div class="space-y-3 lg:col-span-7">
        <div class="flex flex-wrap items-center gap-2">
          <div class="relative">
            <Search class="absolute top-2.5 left-2 h-4 w-4 text-muted-foreground" />
            <Input
              v-model="keyword"
              class="w-52 pl-7"
              placeholder="用户名或姓名"
              data-test="user-keyword"
              @keyup.enter="onSearch"
            />
          </div>
          <select
            v-model="roleFilter"
            class="h-9 rounded-md border bg-background px-2 text-sm"
            data-test="role-filter"
            @change="onSearch"
          >
            <option value="">全部角色</option>
            <option v-for="r in roles" :key="r.id" :value="r.code">{{ r.name }}</option>
          </select>
          <label class="flex items-center gap-1 text-sm">
            <input v-model="onlyActive" type="checkbox" class="h-4 w-4" @change="onSearch" />
            只看启用
          </label>
          <Button size="sm" variant="outline" data-test="btn-search" @click="onSearch">查询</Button>
          <Button size="sm" data-test="btn-create" @click="startCreate">
            <UserPlus class="mr-1 h-4 w-4" />新建用户
          </Button>
        </div>

        <div v-if="loading" class="rounded-lg border py-10 text-center text-sm text-muted-foreground">
          加载中…
        </div>
        <div v-else class="overflow-hidden rounded-lg border">
          <table class="w-full text-sm">
            <thead class="bg-muted/50 text-left text-xs text-muted-foreground">
              <tr>
                <th class="px-3 py-2">用户名</th>
                <th class="px-3 py-2">姓名</th>
                <th class="px-3 py-2">角色</th>
                <th class="px-3 py-2">可访问矿山</th>
                <th class="px-3 py-2">状态</th>
              </tr>
            </thead>
            <tbody>
              <tr
                v-for="u in users"
                :key="u.id"
                class="cursor-pointer border-t hover:bg-muted/40"
                :class="selectedId === u.id ? 'bg-primary/5' : ''"
                data-test="user-row"
                @click="selectUser(u)"
              >
                <td class="px-3 py-2 font-mono text-xs">{{ u.username }}</td>
                <td class="px-3 py-2">{{ u.displayName }}</td>
                <td class="px-3 py-2">
                  <span v-if="u.roles.length === 0" class="text-destructive">未分配角色</span>
                  <Badge v-for="r in u.roles" v-else :key="r.id" variant="secondary" class="mr-1">
                    {{ r.name }}
                  </Badge>
                </td>
                <td class="px-3 py-2 text-xs text-muted-foreground">
                  {{ u.mines.length ? u.mines.map((m) => m.name).join('、') : '—' }}
                </td>
                <td class="px-3 py-2">
                  <Badge :variant="u.isActive ? 'default' : 'outline'">
                    {{ u.isActive ? '启用' : '停用' }}
                  </Badge>
                </td>
              </tr>
              <tr v-if="users.length === 0">
                <td colspan="5" class="px-3 py-8">
                  <EmptyState title="没有匹配的账号" description="换个关键字，或新建一个用户" />
                </td>
              </tr>
            </tbody>
          </table>
        </div>

        <div class="flex items-center justify-between text-xs text-muted-foreground">
          <span>共 {{ total }} 人</span>
          <div class="flex items-center gap-2">
            <Button size="sm" variant="outline" :disabled="page <= 1" @click="goPage(page - 1)">
              上一页
            </Button>
            <span>{{ page }} / {{ totalPages }}</span>
            <Button
              size="sm"
              variant="outline"
              :disabled="page >= totalPages"
              @click="goPage(page + 1)"
            >
              下一页
            </Button>
          </div>
        </div>
      </div>

      <!-- 右：编辑面板 -->
      <div class="lg:col-span-5">
        <div v-if="!selectedUser && mode !== 'create'" class="rounded-lg border p-6">
          <EmptyState
            title="请选择用户"
            description="从左侧点一个账号查看与修改；或点「新建用户」创建一个。"
          />
        </div>

        <div v-else class="space-y-4 rounded-lg border p-4">
          <div class="flex items-center gap-2">
            <UserCog class="h-4 w-4 text-primary" />
            <h3 class="text-sm font-medium">
              {{ mode === 'create' ? '新建用户' : `编辑：${selectedUser?.displayName}` }}
            </h3>
            <Badge v-if="mode === 'view' && selectedUser?.mustChangePassword" variant="outline">
              待首次改密
            </Badge>
          </div>

          <label class="block text-xs text-muted-foreground">
            用户名（登录用，创建后不可改）
            <Input
              v-model="form.username"
              class="mt-1 font-mono"
              :disabled="mode === 'view'"
              data-test="form-username"
            />
          </label>

          <label class="block text-xs text-muted-foreground">
            姓名
            <Input v-model="form.displayName" class="mt-1" data-test="form-displayname" />
          </label>

          <div class="grid grid-cols-2 gap-2">
            <label class="block text-xs text-muted-foreground">
              手机
              <Input v-model="form.phone" class="mt-1" data-test="form-phone" />
            </label>
            <label class="block text-xs text-muted-foreground">
              邮箱
              <Input v-model="form.email" class="mt-1" data-test="form-email" />
            </label>
          </div>

          <label class="flex items-center gap-2 text-sm">
            <input v-model="form.isActive" type="checkbox" class="h-4 w-4" data-test="form-active" />
            启用该账号
            <span class="text-xs text-muted-foreground">（停用后无法登录，历史记录保留）</span>
          </label>

          <div>
            <p class="mb-1 text-xs text-muted-foreground">角色（决定能进哪些菜单、能做哪些操作）</p>
            <div class="flex flex-wrap gap-2">
              <label
                v-for="r in roles"
                :key="r.id"
                class="flex cursor-pointer items-center gap-1 rounded-md border px-2 py-1 text-xs"
                :class="form.roleIds.includes(r.id) ? 'border-primary bg-primary/5' : ''"
              >
                <input
                  type="checkbox"
                  class="h-3.5 w-3.5"
                  :checked="form.roleIds.includes(r.id)"
                  :data-test="`role-${r.code}`"
                  @change="toggleRole(r.id)"
                />
                {{ r.name }}
              </label>
            </div>
          </div>

          <div>
            <p class="mb-1 text-xs text-muted-foreground">
              矿山授权（不勾选任何矿山 = 能登录但看不到任何数据）
            </p>
            <div class="flex flex-wrap gap-2">
              <label
                v-for="m in mines"
                :key="m.id"
                class="flex cursor-pointer items-center gap-1 rounded-md border px-2 py-1 text-xs"
                :class="form.mineIds.includes(m.id) ? 'border-primary bg-primary/5' : ''"
              >
                <input
                  type="checkbox"
                  class="h-3.5 w-3.5"
                  :checked="form.mineIds.includes(m.id)"
                  :data-test="`mine-${m.id}`"
                  @change="toggleMine(m.id)"
                />
                {{ m.name }}
              </label>
            </div>
          </div>

          <label class="block text-xs text-muted-foreground">
            {{ mode === 'create' ? '初始密码（至少 10 位）' : '重置密码（留空则不改）' }}
            <Input
              v-model="form.password"
              type="password"
              class="mt-1"
              autocomplete="new-password"
              data-test="form-password"
            />
          </label>

          <div class="flex items-center gap-2">
            <Button :disabled="saving" data-test="btn-save-user" @click="saveUser">
              <Save class="mr-1 h-4 w-4" />
              {{ mode === 'create' ? '创建' : '保存' }}
            </Button>
            <Button
              v-if="mode === 'view' && form.password.length > 0"
              variant="outline"
              :disabled="saving"
              data-test="btn-reset-password"
              @click="resetPassword"
            >
              <KeyRound class="mr-1 h-4 w-4" />重置密码
            </Button>
            <Button
              v-if="mode === 'create'"
              variant="ghost"
              @click="
                () => {
                  mode = 'view'
                  selectedId = null
                }
              "
            >
              取消
            </Button>
          </div>
        </div>
      </div>
    </div>

    <!-- ============ 角色权限 ============ -->
    <div v-else class="grid gap-4 lg:grid-cols-12">
      <div class="space-y-2 lg:col-span-4">
        <button
          v-for="r in roles"
          :key="r.id"
          type="button"
          class="w-full rounded-lg border p-3 text-left transition hover:bg-muted/40"
          :class="roleId === r.id ? 'border-primary bg-primary/5' : ''"
          data-test="role-card"
          @click="pickRole(r)"
        >
          <div class="flex items-center justify-between">
            <span class="text-sm font-medium">{{ r.name }}</span>
            <Badge variant="secondary">{{ r.userCount }} 人</Badge>
          </div>
          <p class="mt-1 font-mono text-[11px] text-muted-foreground">{{ r.code }}</p>
        </button>
      </div>

      <div v-if="selectedRole" class="space-y-3 lg:col-span-8">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div>
            <h3 class="text-sm font-medium">{{ selectedRole.name }} 的权限</h3>
            <p class="text-xs text-muted-foreground">
              修改后该角色下的 {{ selectedRole.userCount }} 名用户需重新登录才生效
            </p>
          </div>
          <Button :disabled="saving || !permDirty" data-test="btn-save-perms" @click="savePerms">
            <Save class="mr-1 h-4 w-4" />保存权限
            <span v-if="permDirty" class="ml-1 text-xs">（有未保存修改）</span>
          </Button>
        </div>

        <div class="space-y-2">
          <div
            v-for="p in selectedRole.packages"
            :key="p.pkg"
            class="rounded-lg border p-3"
            data-test="pkg-row"
          >
            <div class="flex flex-wrap items-center gap-2">
              <span class="w-6 shrink-0 font-mono text-xs text-muted-foreground">{{ p.pkg }}</span>
              <span class="text-sm font-medium">{{ p.label }}</span>
              <span class="rounded px-2 py-0.5 text-xs" :class="levelClass[p.level]">
                {{ levelText[p.level] ?? p.level }}
              </span>
              <Badge v-for="c in p.extra" :key="c" variant="outline" class="font-mono text-[10px]">
                特权 {{ c }}
              </Badge>
              <span class="flex-1" />
              <Button size="sm" variant="ghost" @click="bulk(p, 'read')">整包只读</Button>
              <Button size="sm" variant="ghost" @click="bulk(p, 'edit')">整包可编辑</Button>
              <Button size="sm" variant="ghost" @click="bulk(p, 'clear')">清空</Button>
            </div>

            <details class="mt-2">
              <summary class="cursor-pointer text-xs text-muted-foreground">
                展开明细（{{ p.held.length }} / {{ p.codes.length }} 条）
              </summary>
              <div class="mt-2 flex flex-wrap gap-x-4 gap-y-1">
                <label
                  v-for="c in p.codes"
                  :key="c"
                  class="flex items-center gap-1 font-mono text-[11px]"
                >
                  <input
                    type="checkbox"
                    class="h-3.5 w-3.5"
                    :checked="has(c)"
                    :data-test="`perm-${c}`"
                    @change="togglePerm(c)"
                  />
                  {{ c }}
                </label>
              </div>
            </details>
          </div>
        </div>

        <p class="text-xs text-muted-foreground">
          权限码明细里的 export / approve 是跨档位特权：出图、出表、审批这类"一次放行、
          影响面很大"的动作，不随"可编辑"一起给。
        </p>
      </div>
    </div>
  </PageSection>
</template>
