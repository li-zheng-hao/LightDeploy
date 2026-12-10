import { useEffect, useMemo, useRef, useState } from "react"
import { RefreshCw } from "lucide-react"
import { toast } from "@/components/ui/sonner"
import { getAgentVersion, getAllAgent, updateAgent } from "@/api/agent"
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
  const [loading, setLoading] = useState(false)
  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(10)
  const [file, setFile] = useState<File | null>(null)
  const [retryTick, setRetryTick] = useState(0)
  // 记录已经请求过版本的 Agent，失败也不移除，避免失败后立即重复请求。
  const requested = useRef<Set<number>>(new Set())

  const load = async () => {
    setLoading(true)
    try {
      const response = await getAllAgent()
      requested.current.clear()
      setAgents(response.data.map((item) => ({ ...item, version: "加载中..." })))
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
  }, [pageKey, retryTick])

  const retryVersions = () => {
    requested.current.clear()
    setAgents((current) => current.map((item) => ({ ...item, version: "加载中...", versionError: undefined })))
    setRetryTick((value) => value + 1)
  }

  const upload = async () => {
    if (!file || !selected.length) return
    if (!window.confirm(`确定要更新选中的 ${selected.length} 个 Agent 吗？`)) return
    try {
      for (const targetId of selected) {
        await updateAgent({ file, agentServiceName: "LightDeployAgentV2", targetId })
      }
      toast.success("更新文件上传成功")
      setFile(null)
      await load()
    } catch {
      toast.error("更新文件上传失败")
    }
  }

  return (
    <Card>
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
          <input type="file" disabled={!selected.length} onChange={(event) => setFile(event.target.files?.[0] || null)} />
          <Button disabled={!selected.length || !file} onClick={() => void upload()}>上传更新文件</Button>
        </div>
      </CardContent>
    </Card>
  )
}