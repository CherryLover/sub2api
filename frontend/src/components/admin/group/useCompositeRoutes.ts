// ============================================================================
// Composite 路由弹窗的状态与 API 逻辑
// ----------------------------------------------------------------------------
// 职责：路由列表加载/排序、新增/编辑表单、保存/删除、路由预览。
// 会话：open(group) 开启一次弹窗会话，close() 清空；group 为空时所有请求跳过。
// 新路由的目标平台沿用本次会话上一次保存的平台（首次为 openai），
// 避免连续录入非 openai 路由时被静默重置为 openai。
// ============================================================================

import { reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import { useAppStore } from '@/stores/app'
import type {
  AdminGroup,
  CompositeModelRoute,
  CompositeModelRouteInput,
  CompositeRouteDecision,
  CompositeRouteEndpoint,
  CompositeRouteMatchType,
  GroupPlatform
} from '@/types'

export type ConcreteGroupPlatform = Exclude<GroupPlatform, 'composite'>

export type CompositeRouteFormState = {
  public_model: string
  match_type: CompositeRouteMatchType
  target_platform: ConcreteGroupPlatform
  upstream_model: string
  endpoint: CompositeRouteEndpoint
  priority: number
  enabled: boolean
  notes: string
}

const INITIAL_TARGET_PLATFORM: ConcreteGroupPlatform = 'openai'
const DEFAULT_PRIORITY = 100

type LegacyApiError = { response?: { data?: { detail?: string; message?: string } } }

/** 与原 GroupsView 一致：只取 response.data.detail / message，否则用兜底文案。 */
function routeErrorMessage(error: unknown, fallback: string): string {
  const data = (error as LegacyApiError | null)?.response?.data
  return data?.detail || data?.message || fallback
}

function sortRoutes(routes: CompositeModelRoute[]): CompositeModelRoute[] {
  return routes.sort((a, b) => a.priority - b.priority || a.id - b.id)
}

function blankForm(targetPlatform: ConcreteGroupPlatform): CompositeRouteFormState {
  return {
    public_model: '',
    match_type: 'exact',
    target_platform: targetPlatform,
    upstream_model: '',
    endpoint: 'any',
    priority: DEFAULT_PRIORITY,
    enabled: true,
    notes: ''
  }
}

function formToInput(form: CompositeRouteFormState): CompositeModelRouteInput {
  return {
    public_model: form.public_model.trim(),
    match_type: form.match_type,
    target_platform: form.target_platform,
    upstream_model: form.upstream_model.trim(),
    endpoint: form.endpoint,
    priority: Number(form.priority) || DEFAULT_PRIORITY,
    enabled: form.enabled,
    notes: form.notes.trim()
  }
}

export function useCompositeRoutes() {
  const { t } = useI18n()
  const appStore = useAppStore()

  const group = ref<AdminGroup | null>(null)
  const routes = ref<CompositeModelRoute[]>([])
  const loading = ref(false)
  const saving = ref(false)
  const editingId = ref<number | null>(null)
  const lastTargetPlatform = ref<ConcreteGroupPlatform>(INITIAL_TARGET_PLATFORM)
  const form = reactive<CompositeRouteFormState>(blankForm(INITIAL_TARGET_PLATFORM))

  const previewModel = ref('')
  const previewEndpoint = ref<CompositeRouteEndpoint>('any')
  const previewLoading = ref(false)
  const previewDecision = ref<CompositeRouteDecision | null>(null)

  const fail = (error: unknown, fallbackKey: string, logLabel: string) => {
    appStore.showError(routeErrorMessage(error, t(fallbackKey)))
    console.error(logLabel, error)
  }

  const resetForm = () => {
    editingId.value = null
    Object.assign(form, blankForm(lastTargetPlatform.value))
  }

  const editRoute = (route: CompositeModelRoute) => {
    editingId.value = route.id
    Object.assign(form, {
      public_model: route.public_model,
      match_type: route.match_type,
      target_platform: route.target_platform,
      upstream_model: route.upstream_model,
      endpoint: route.endpoint,
      priority: route.priority || DEFAULT_PRIORITY,
      enabled: route.enabled,
      notes: route.notes || ''
    })
  }

  const loadRoutes = async () => {
    if (!group.value) return
    loading.value = true
    try {
      routes.value = sortRoutes(await adminAPI.groups.listCompositeRoutes(group.value.id))
    } catch (error: unknown) {
      fail(error, 'admin.groups.compositeRoutes.failedToLoad', 'Error loading composite routes:')
    } finally {
      loading.value = false
    }
  }

  const persistRoute = async (groupId: number, payload: CompositeModelRouteInput) => {
    if (editingId.value) {
      await adminAPI.groups.updateCompositeRoute(groupId, editingId.value, payload)
      appStore.showSuccess(t('admin.groups.compositeRoutes.routeUpdated'))
      return
    }
    await adminAPI.groups.createCompositeRoute(groupId, payload)
    appStore.showSuccess(t('admin.groups.compositeRoutes.routeCreated'))
  }

  const saveRoute = async () => {
    if (!group.value) return
    if (!form.public_model.trim()) {
      appStore.showError(t('admin.groups.compositeRoutes.publicModelRequired'))
      return
    }
    saving.value = true
    try {
      const payload = formToInput(form)
      await persistRoute(group.value.id, payload)
      lastTargetPlatform.value = payload.target_platform
      resetForm()
      await loadRoutes()
    } catch (error: unknown) {
      fail(error, 'admin.groups.compositeRoutes.failedToSave', 'Error saving composite route:')
    } finally {
      saving.value = false
    }
  }

  const deleteRoute = async (route: CompositeModelRoute) => {
    if (!group.value) return
    if (!window.confirm(t('admin.groups.compositeRoutes.deleteConfirm'))) return
    try {
      await adminAPI.groups.deleteCompositeRoute(group.value.id, route.id)
      if (editingId.value === route.id) resetForm()
      appStore.showSuccess(t('admin.groups.compositeRoutes.routeDeleted'))
      await loadRoutes()
    } catch (error: unknown) {
      fail(error, 'admin.groups.compositeRoutes.failedToDelete', 'Error deleting composite route:')
    }
  }

  const previewRoute = async () => {
    if (!group.value || !previewModel.value.trim()) return
    previewLoading.value = true
    try {
      previewDecision.value = await adminAPI.groups.previewCompositeRoute(group.value.id, {
        model: previewModel.value.trim(),
        endpoint: previewEndpoint.value
      })
    } catch (error: unknown) {
      fail(error, 'admin.groups.compositeRoutes.failedToPreview', 'Error previewing composite route:')
    } finally {
      previewLoading.value = false
    }
  }

  const startSession = (nextGroup: AdminGroup | null) => {
    group.value = nextGroup
    routes.value = []
    previewModel.value = ''
    previewEndpoint.value = 'any'
    previewDecision.value = null
    lastTargetPlatform.value = INITIAL_TARGET_PLATFORM
    resetForm()
  }

  const open = async (nextGroup: AdminGroup) => {
    startSession(nextGroup)
    await loadRoutes()
  }

  const close = () => startSession(null)

  return {
    group,
    routes,
    loading,
    saving,
    editingId,
    form,
    previewModel,
    previewEndpoint,
    previewLoading,
    previewDecision,
    open,
    close,
    loadRoutes,
    resetForm,
    editRoute,
    saveRoute,
    deleteRoute,
    previewRoute
  }
}
