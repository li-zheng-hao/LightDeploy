import { apiClient } from './apiClient'
import type { LogEvent } from '@/util/sse'

// 部署历史记录类型
export interface DeployHistory {
  id: number // 修改为数字类型
  serviceId: number // 添加服务ID字段
  deployTime: string // 修改字段名为deployTime
  comment?: string // 修改message为comment
}

// 获取部署历史
export const getDeployHistory = (serviceId: string|number) => {
  return apiClient.get<DeployHistory[]>(`/api/history/${serviceId}`)
}

// 部署服务
export const deployService = (serviceId: number, targetIds: number[], comment: string, useFastMode: boolean, sendWecomNotify: boolean, taskId: string, prepareConcurrency = 3, deployConcurrency = 1) => {
  return apiClient.post('/api/deploy/deploy-service', { serviceId, targetIds, comment, useFastMode, sendWecomNotify, taskId, prepareConcurrency, deployConcurrency })
}

export const createDeployTask = () => {
  return apiClient.post<{ taskId: string }>('/api/deploy/tasks', {}, { timeout: 10000 })
}

export const getTaskLogs = (taskId: string, after = 0) => {
  return apiClient.get<{ events: LogEvent[], truncated: boolean, finished: boolean }>(`/api/deploy/tasks/${taskId}/logs`, { params: { after }, timeout: 10000 })
}


// 启动服务
export const updateEnvironment = (serviceId: number, targetIds: number[], restart: boolean) =>
  apiClient.post<{results: string[], failed: boolean}>("/api/deploy/update-environment", { serviceId, targetIds, restart })

export const startService = (serviceId: number, targetIds: number[]) => {
  return apiClient.post('/api/deploy/start-service', { serviceId, targetIds })
}

// 停止服务
export const stopService = (serviceId: number, targetIds: number[]) => {
  return apiClient.post('/api/deploy/stop-service', { serviceId, targetIds })
}

// 获取部署日志
export const getDeployLogs = (serviceId: number|string) => {
  return apiClient.get<DeployHistory[]|null>(`/api/history/${serviceId}`)
} 


// 历史记录响应类型
export interface HistoryResponse {
  id: number
  serviceId: number
  serviceName: string
  deployTime: string
  comment: string
  environment: string
}


export interface HistoryPageListResponse {
  data: HistoryResponse[]
  total: number
}

// 获取历史部署记录分页列表
export const getDeployHistoryPageList = (page: number, pageSize: number,serviceId:number|undefined|null) => {
  return apiClient.get<HistoryPageListResponse>(`/api/history/page-list?page=${page}&pageSize=${pageSize}&serviceId=${serviceId}`)
}



