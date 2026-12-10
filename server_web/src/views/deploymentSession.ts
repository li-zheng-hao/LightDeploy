import type { LogEvent } from "@/util/sse"

export interface PublishOptions {
  comment: string
  fastMode: boolean
  sendWecomNotify: boolean
}

export function initialPublishOptions(): PublishOptions {
  return { comment: "", fastMode: true, sendWecomNotify: false }
}

interface TaskStream {
  lastEventID: number
  start(): void
  stop(): void
  ensureConnected(): Promise<void>
  replay(events: LogEvent[]): void
  reportGap(): void
  url?: string
}

interface DeploymentSessionDependencies {
  createTask(): Promise<string>
  publish(serviceId: number, targetIds: number[], comment: string, fastMode: boolean, sendWecomNotify: boolean, taskId: string): Promise<void>
  taskLogs(taskId: string, after: number): Promise<{ events: LogEvent[]; truncated: boolean; finished: boolean }>
  connect(url: string, onMessage: (message: string) => void, onComplete?: () => void): TaskStream
  append(message: string): void
  clear(): void
  state(state: string): void
}

export class DeploymentSession {
  private globalStream: TaskStream | null = null
  private closed = false
  private readonly deps: DeploymentSessionDependencies

  constructor(deps: DeploymentSessionDependencies) {
    this.deps = deps
  }

  open() {
    this.closed = false
    this.globalStream = this.connect("/api/sse/connect")
  }

  close() {
    this.closed = true
    this.globalStream?.stop()
    this.globalStream = null
  }

  async runAction(_label: string, action: () => Promise<void>) {
    await action()
  }

  async publish(serviceId: number, targetIds: number[], options: PublishOptions) {
    if (this.closed) return
    this.deps.clear()
    this.deps.append("正在建立部署日志连接")
    let submitted = false
    let taskFinished = false
    let taskId: string | null = null
    let taskStream: TaskStream | null = null
    try {
      taskId = await this.deps.createTask()
      taskStream = this.connect(`/api/sse/connect?taskId=${encodeURIComponent(taskId)}`, undefined, () => { taskFinished = true })
      await taskStream.ensureConnected()
      this.deps.append("开始部署服务")
      submitted = true
      await this.deps.publish(serviceId, targetIds, options.comment, options.fastMode, options.sendWecomNotify, taskId)
    } catch (error) {
      this.deps.append(`${submitted ? "部署请求失败: " : "部署尚未提交: "}${error}`)
    } finally {
      if (!this.closed && submitted && taskId && taskStream) {
        try {
          const snapshot = await this.deps.taskLogs(taskId, taskStream.lastEventID)
          if (snapshot.truncated) taskStream.reportGap()
          taskStream.replay(snapshot.events)
          taskFinished ||= snapshot.finished
        } catch (error) {
          this.deps.append(`补取部署日志失败，恢复连接后将自动重试: ${error}`)
        }
      }
      taskStream?.stop()
      if (!this.closed) {
        this.globalStream?.stop()
        this.globalStream = null
        if (!submitted || taskFinished) this.globalStream = this.connect("/api/sse/connect")
      }
    }
  }

  private connect(url: string, onMessage?: (message: string) => void, onComplete?: () => void) {
    const stream = this.deps.connect(url, onMessage ?? ((message) => this.deps.append(message)), onComplete)
    stream.start()
    return stream
  }
}
