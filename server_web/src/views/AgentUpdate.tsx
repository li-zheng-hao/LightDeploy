import { useEffect, useMemo, useRef, useState } from "react"
import { RefreshCw } from "lucide-react"
import { toast } from "@/components/ui/sonner"
import { getAgentVersion, getAllAgent, updateAgent } from "@/api/agent"
import { Dialog, DialogContent, DialogTitle, DialogDescription } from "@/components/ui/dialog"
import { Alert } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card"
import { Checkbox } from "@/components/ui/checkbox"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"

interface Agent {
  id: number
  host: string
  version: string
  versionError?: string
  status?: string
  lastHeartbeat?: string
}

function readErrorMessage(error: unknown) {
  const message = (error as { response?: { data?: { message?: string } } })?.response?.data?.message
  if (message) return message
  return error instanceof Error ? error.message : String(error)
}

export default function AgentUpdate() {
  const [agents, setAgents] = useState<Agent[]>([])
  const [selected, setSelected] = useState<number[]>([])
  const [progress, setProgress] = useState<{ sent: number; total: number; host: string } | null>(null)
  const [loading, setLoading] = useState(false)
  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(10)
  const fileInput = useRef<HTMLInputElement>(null)
  const [file, setFile] = useState<File | null>(null)
  const [retryTick, setRetryTick] = useState(0)
  // 记录已经请求过版本的 Agent，失败也不移除，避免失败后立即重复请求。
  const requested = useRef<Set<number>>(new Set())

  const load = async () => {
    setLoading(true)
    try {
      const response = await getAllAgent()
      requested.current.clear()
      const sorted = [...response.data].sort((a, b) => a.host.localeCompare(b.host, "en", { numeric: true }))
      setAgents(sorted.map((item) => ({ ...item, version: "加载中..." })))
      setPage(1)
    } catch {
      toast.error("获取 Agent 列表失败")
    } finally {
      setLoading(false)
    }
  }

  useEffect(() => {
    void load()
  }, [])

  const pageAgents = useMemo(
    () => agents.slice((page - 1) * pageSize, page * pageSize),
    [agents, page, pageSize],
  )
  const maxPage = Math.max(1, Math.ceil(agents.length / pageSize))
  const pageKey = pageAgents.map((agent) => agent.id).join(",")
  const failedAgents = pageAgents.filter((agent) => agent.versionError)
  const firstFailure = failedAgents[0]?.versionError

  useEffect(() => {
    if (loading) return
    pageAgents.forEach((agent) => {
      if (requested.current.has(agent.id)) return
      requested.current.add(agent.id)
      void getAgentVersion(agent.id)
        .then((response) => {
          setAgents((current) => current.map((item) => item.id === agent.id
            ? { ...item, version: response.data.version || "-", versionError: undefined }
            : item))
        })
        .catch((error: unknown) => {
          setAgents((current) => current.map((item) => item.id === agent.id
            ? { ...item, version: "获取失败", versionError: readErrorMessage(error) }
            : item))
        })
    })
    // pageKey 表示当前页的 Agent 集合，分页或刷新后才需要重新请求。
  }, [pageKey, retryTick, loading])

  const retryVersions = () => {
    requested.current.clear()
    setAgents((current) => current.map((item) => ({ ...item, version: "加载中...", versionError: undefined })))
    setRetryTick((value) => value + 1)
  }

  const upload = async () => {
    if (loading || progress || !file || !selected.length) return
    if (!window.confirm(`确定要更新选中的 ${selected.length} 个 Agent 吗？`)) return
    const total = selected.length
    let sent = 0
    let host = ""
    try {
      for (const targetId of selected) {
        host = agents.find(agent => agent.id === targetId)?.host || `#${targetId}`
        setProgress({ sent, total, host })
        await updateAgent({ file, agentServiceName: "LightDeployAgentV2", targetId })
        sent++
      }
      setProgress({ sent, total, host })
      toast.success(`已向 ${total} 台 Agent 发送更新指令`)
      setSelected([])
      setFile(null)
      if (fileInput.current) fileInput.current.value = ""
      await load()
    } catch (error) {
      setSelected(selected.slice(sent))
      toast.error(`${host} 更新请求失败（已发送 ${sent}/${total}）：${readErrorMessage(error)}`)
    } finally {
      setProgress(null)
    }
  }

  return (
    <Card>
      <Dialog open={progress !== null}>
        {progress && (
          <DialogContent className="max-w-sm [&>button]:hidden">
            <DialogTitle className="flex items-center gap-2">
              <RefreshCw className="h-5 w-5 animate-spin" aria-hidden="true" />
              正在更新 Agent
            </DialogTitle>
            <DialogDescription aria-live="polite" className="break-all">
              {progress.sent === progress.total
                ? "指令已发送，正在刷新列表…"
                : `正在向第 ${progress.sent + 1} 台发送更新请求：${progress.host}`}
            </DialogDescription>
            <div className="space-y-2">
              <div className="flex justify-between text-sm tabular-nums">
                <span>已发送 {progress.sent} / {progress.total} 台</span>
                <span>{Math.floor(progress.sent * 100 / progress.total)}%</span>
              </div>
              <progress className="block h-2 w-full accent-primary" aria-label="批量发送进度" value={progress.sent} max={progress.total} />
            </div>
          </DialogContent>
        )}
      </Dialog>
      <CardHeader>
        <div className="flex flex-wrap items-center justify-between gap-3">
          <CardTitle>Agent 管理</CardTitle>
          <Button variant="outline" size="sm" onClick={() => void load()} disabled={loading}>
            <RefreshCw className={`h-4 w-4 ${loading ? "animate-spin" : ""}`} />
            刷新列表
          </Button>
        </div>
      </CardHeader>
      <CardContent className="space-y-5">
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead className="w-10">
                <Checkbox
                  checked={pageAgents.length > 0 && pageAgents.every((agent) => selected.includes(agent.id))}
                  onCheckedChange={(checked) => setSelected(checked
                    ? Array.from(new Set([...selected, ...pageAgents.map((agent) => agent.id)]))
                    : selected.filter((id) => !pageAgents.some((agent) => agent.id === id)))}
                />
              </TableHead>
              <TableHead>地址</TableHead>
              <TableHead>版本号</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {pageAgents.length === 0 ? (
              <TableRow>
                <TableCell colSpan={3} className="h-24 text-center text-muted-foreground">
                  {loading ? "加载中..." : "暂无 Agent"}
                </TableCell>
              </TableRow>
            ) : pageAgents.map((agent) => (
              <TableRow key={agent.id}>
                <TableCell>
                  <Checkbox
                    checked={selected.includes(agent.id)}
                    onCheckedChange={(checked) => setSelected((current) => checked
                      ? [...current, agent.id]
                      : current.filter((id) => id !== agent.id))}
                  />
                </TableCell>
                <TableCell>{agent.host}</TableCell>
                <TableCell
                  className={agent.versionError ? "text-destructive" : undefined}
                  title={agent.versionError}
                >
                  {agent.version}
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
        <div className="flex items-center justify-between text-sm text-muted-foreground">
          <span>共 {agents.length} 个 Agent</span>
          <div className="flex items-center gap-2">
            <select
              className="h-8 rounded border border-input bg-background px-2"
              value={pageSize}
              onChange={(event) => {
                setPageSize(Number(event.target.value))
                setPage(1)
              }}
            >
              <option value={10}>10 / 页</option>
              <option value={20}>20 / 页</option>
              <option value={50}>50 / 页</option>
            </select>
            <Button variant="outline" size="sm" disabled={page <= 1} onClick={() => setPage((value) => value - 1)}>上一页</Button>
            <span>{page} / {maxPage}</span>
            <Button variant="outline" size="sm" disabled={page >= maxPage} onClick={() => setPage((value) => value + 1)}>下一页</Button>
          </div>
        </div>
        {failedAgents.length > 0 && (
          <Alert className="flex flex-wrap items-center justify-between gap-3">
            <span title={firstFailure}>
              有 {failedAgents.length} 个 Agent 版本获取失败，请确认目标机 Agent 服务已启动（默认端口 9002），可悬浮版本号查看原因。
            </span>
            <Button variant="outline" size="sm" onClick={retryVersions}>重新获取</Button>
          </Alert>
        )}
        <Alert>请选择要更新的 Agent，并上传新版本的程序文件。</Alert>
        <div className="flex flex-wrap items-center gap-3">
          <input ref={fileInput} type="file" disabled={!selected.length} onChange={(event) => setFile(event.target.files?.[0] || null)} />
          <Button disabled={loading || !!progress || !selected.length || !file} onClick={() => void upload()}>上传更新文件</Button>
        </div>
      </CardContent>
    </Card>
  )
}