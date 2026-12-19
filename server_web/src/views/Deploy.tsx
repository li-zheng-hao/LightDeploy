import { useEffect, useMemo, useRef, useState } from "react"
import { Play, Power, Rocket, Square, Trash2, X } from "lucide-react"
import { toast } from "@/components/ui/sonner"
import { Alert } from "@/components/ui/alert"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card"
import { Checkbox } from "@/components/ui/checkbox"
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Textarea } from "@/components/ui/textarea"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { getDeployHistory, createDeployTask, getTaskLogs, deployService, updateEnvironment, startService, stopService, type DeployHistory } from "@/api/deploy"
import { deleteService, getServiceList, getServiceStatus, installService, type DeployService } from "@/api/service"
import { getTargetList, type DeployTarget } from "@/api/target"
import { SSEClient, type SSEState } from "@/util/sse"

const stateLabels: Record<SSEState, string> = { connecting: "日志连接中", connected: "日志已连接", reconnecting: "日志重连中", disconnected: "日志已断开" }
async function loadServiceData(serviceId: number) {
  const [targetResponse, statusResponse, historyResponse] = await Promise.all([
    getTargetList(serviceId),
    getServiceStatus(serviceId),
    getDeployHistory(serviceId),
  ])
  const statuses = statusResponse.data || []
  const targets = targetResponse.data.map((target) => ({
    ...target,
    ...statuses.find((status) => status.targetId === target.id),
  }))
  return { targets, history: historyResponse.data }
}

export default function Deploy() {
  const [prepareConcurrency, setPrepareConcurrency] = useState(3)
  const [deployConcurrency, setDeployConcurrency] = useState(1)
  const [services, setServices] = useState<DeployService[]>([]); const [environment, setEnvironment] = useState("all"); const [group, setGroup] = useState("all"); const [serviceName, setServiceName] = useState("all"); const [serviceId, setServiceId] = useState<number | null>(null); const [targets, setTargets] = useState<DeployTarget[]>([]); const [selectedTargets, setSelectedTargets] = useState<number[]>([]); const [history, setHistory] = useState<DeployHistory[]>([]); const [logs, setLogs] = useState<string[]>([]); const [showPublish, setShowPublish] = useState(false); const [comment, setComment] = useState(""); const [fastMode, setFastMode] = useState(true); const [notify, setNotify] = useState(false); const [deploying, setDeploying] = useState(false); const [sseState, setSseState] = useState<SSEState>("connecting"); const logRef = useRef<HTMLDivElement>(null); const sseRef = useRef<SSEClient | null>(null); const unmounted = useRef(false)
  useEffect(() => { getServiceList().then((response) => { setServices(response.data); const saved = Number(localStorage.getItem("selectedServiceId")); if (saved) { const service = response.data.find((item) => item.id === saved); if (service) { setEnvironment(service.environment || "默认环境"); setGroup(service.groupName); setServiceName(service.serviceName); setServiceId(saved) } } }).catch(() => toast.error("加载服务列表失败")); return () => { unmounted.current = true; sseRef.current?.stop() } }, [])
  useEffect(() => { const client = connectLogs(); return () => client.stop() }, [])
  const serviceScope = useMemo(() => ({ id: serviceId }), [serviceId])
  const activeScope = useRef(serviceScope)
  useEffect(() => {
    activeScope.current = serviceScope
    setSelectedTargets([])
    setTargets([])
    setHistory([])
    if (!serviceId) return

    let cancelled = false
    loadServiceData(serviceId)
      .then(({ targets, history }) => {
        if (cancelled) return
        setTargets(targets)
        setHistory(history)
      })
      .catch(() => { if (!cancelled) toast.error("加载服务数据失败") })
    return () => { cancelled = true }
  }, [serviceId, serviceScope])
  useEffect(() => { if (logRef.current) logRef.current.scrollTop = logRef.current.scrollHeight }, [logs])
  const [syncing, setSyncing] = useState(false)
  const environments = useMemo(() => Array.from(new Set(services.map((item) => item.environment || "默认环境"))), [services]); const groups = useMemo(() => Array.from(new Set(services.filter((item) => environment === "all" || (item.environment || "默认环境") === environment).map((item) => item.groupName))), [services, environment]); const names = useMemo(() => Array.from(new Set(services.filter((item) => (environment === "all" || (item.environment || "默认环境") === environment) && (group === "all" || item.groupName === group)).map((item) => item.serviceName))), [services, environment, group]); const selected = services.find((item) => item.id === serviceId); const canAct = Boolean(serviceId && selectedTargets.length && !syncing && !deploying)
  const selectEnvironment = (value: string) => { setEnvironment(value); setGroup("all"); setServiceName("all"); setServiceId(null); resetData() }; const selectGroup = (value: string) => { setGroup(value); setServiceName("all"); setServiceId(null); resetData() }; const selectService = (value: string) => { setServiceName(value); const found = services.find((item) => item.serviceName === value && item.groupName === group && (item.environment || "默认环境") === environment); const id = found?.id || null; setServiceId(id); if (id) localStorage.setItem("selectedServiceId", String(id)) }
  const [showEnvironment, setShowEnvironment] = useState(false)
  const [restart, setRestart] = useState(true)

  const chosen = targets.filter(t => selectedTargets.includes(t.id))
  async function syncEnvironment() {
    if (!serviceId || syncing) return
    setShowEnvironment(false)
    setSyncing(true)
    setLogs(["正在更新服务环境变量…"])
    try {
      const { data } = await updateEnvironment(serviceId, selectedTargets, restart)
      if (activeScope.current !== serviceScope) return
      setLogs(data.results)
      if (data.failed) toast.error("部分目标更新失败，请查看日志")
      else toast.success("环境变量同步完成")
      await refreshService()
    } catch {
      if (activeScope.current === serviceScope) setLogs(["更新请求异常，请核对目标状态和服务端版本"])
    } finally { setSyncing(false) }
  }
  function resetData() { setTargets([]); setHistory([]); setSelectedTargets([]); setLogs([]) }
  function connectLogs(url = "/api/sse/connect", onComplete = () => {}) { sseRef.current?.stop(); const client = new SSEClient(url, (message) => { if (!unmounted.current) setLogs((current) => [...current, message]) }, () => {}, setSseState, onComplete); sseRef.current = client; client.start(); return client }
  const action = async (label: string, handler: () => Promise<unknown>) => { if (!serviceId || !selectedTargets.length) return; setLogs([]); setLogs([`开始${label}`]); connectLogs(); try { await handler(); await refreshService(); setLogs((current) => [...current, `${label}成功`]) } catch (error) { setLogs((current) => [...current, `${label}失败: ${error}`]); toast.error(`${label}失败`) } }
  const refreshService = async () => {
    if (!serviceId || activeScope.current !== serviceScope) return
    try {
      const { targets, history } = await loadServiceData(serviceId)
      if (activeScope.current !== serviceScope) return
      setTargets(targets)
      setHistory(history)
    } catch {
      if (activeScope.current === serviceScope) toast.error("刷新服务数据失败")
    }
  }
  const publish = async () => { if (!serviceId || !selectedTargets.length || deploying) return; setDeploying(true); const taskIdResponse = await createDeployTask(); const taskId = taskIdResponse.data.taskId; let submitted = false; let taskFinished = false; const taskClient = connectLogs(`/api/sse/connect?taskId=${encodeURIComponent(taskId)}`, () => { taskFinished = true }); try { await taskClient.ensureConnected(); setLogs((current) => [...current, "开始部署服务"]); submitted = true; await deployService(serviceId, selectedTargets, comment, fastMode, notify, taskId, prepareConcurrency, deployConcurrency); setComment(""); setNotify(false); await refreshService() } catch (error) { setLogs((current) => [...current, `${submitted ? "部署请求失败: " : "部署尚未提交: "}${error}`]) } finally { if (submitted) { try { const response = await getTaskLogs(taskId, taskClient.lastEventID); if (response.data.truncated) taskClient.reportGap(); taskClient.replay(response.data.events); taskFinished ||= response.data.finished } catch (error) { setLogs((current) => [...current, `补取部署日志失败: ${error}`]) } } taskClient.stop(); setDeploying(false); if (!submitted || taskFinished) connectLogs() } }
  return <div className="space-y-6"><div><h1 className="text-2xl font-semibold">部署列表</h1><p className="mt-1 text-sm text-muted-foreground">选择服务和目标主机，执行发布与服务控制操作。</p></div><div className="grid gap-6 xl:grid-cols-[360px_1fr]"><div className="space-y-6"><Card><CardHeader><CardTitle>服务选择</CardTitle></CardHeader><CardContent className="space-y-4"><Select value={environment} onValueChange={selectEnvironment}><SelectTrigger><SelectValue placeholder="环境" /></SelectTrigger><SelectContent><SelectItem value="all">全部环境</SelectItem>{environments.map((value) => <SelectItem key={value} value={value}>{value}</SelectItem>)}</SelectContent></Select><Select value={group} onValueChange={selectGroup}><SelectTrigger><SelectValue placeholder="服务分组" /></SelectTrigger><SelectContent><SelectItem value="all">全部分组</SelectItem>{groups.map((value) => <SelectItem key={value} value={value}>{value}</SelectItem>)}</SelectContent></Select><Select value={serviceName} onValueChange={selectService}><SelectTrigger><SelectValue placeholder="服务名称" /></SelectTrigger><SelectContent><SelectItem value="all">请选择服务</SelectItem>{names.map((value) => <SelectItem key={value} value={value}>{value}</SelectItem>)}</SelectContent></Select><div className="grid grid-cols-2 gap-2"><Button disabled={!canAct} onClick={() => { setFastMode(true); setPrepareConcurrency(3); setDeployConcurrency(1); setShowPublish(true) }}><Rocket />开始部署</Button><Button variant="outline" disabled={!canAct} onClick={() => void action("安装服务", () => installService(serviceId!, selectedTargets))}><Power />安装</Button><Button variant="outline" disabled={!canAct} onClick={() => void action("启动服务", () => startService(serviceId!, selectedTargets))}><Play />启动</Button><Button variant="outline" disabled={!canAct} onClick={() => void action("停止服务", () => stopService(serviceId!, selectedTargets))}><Square />停止</Button><Button className="col-span-2" variant="outline" disabled={!canAct || chosen.some(t => t.osType === "linux")} onClick={() => { setRestart(true); setShowEnvironment(true) }}>{syncing ? "更新中…" : "更新环境变量"}</Button><Button variant="destructive" disabled={!canAct || !selected?.serviceName} onClick={() => void action("删除Windows/Linux服务", () => deleteService(selected!.serviceName, selectedTargets))}><Trash2 />删除服务</Button><Button variant="ghost" disabled={!logs.length} onClick={() => setLogs([])}><X />清空日志</Button></div></CardContent></Card><Card><CardHeader><CardTitle>发布历史</CardTitle></CardHeader><CardContent className="space-y-3">{history.length === 0 ? <p className="text-sm text-muted-foreground">暂无记录</p> : history.slice(0, 8).map((item) => <div key={item.id} className="border-b pb-3 text-sm last:border-0"><div className="font-medium">{item.deployTime}</div>{item.comment && <div className="mt-1 text-xs text-muted-foreground">{item.comment}</div>}</div>)}</CardContent></Card></div><div className="space-y-6"><Card><CardHeader><CardTitle>发布目标</CardTitle></CardHeader><CardContent><Table><TableHeader><TableRow><TableHead className="w-10"><Checkbox checked={targets.length > 0 && selectedTargets.length === targets.length} onCheckedChange={(checked) => setSelectedTargets(checked ? targets.map((target) => target.id) : [])} /></TableHead>{["编号", "状态", "IP", "端口", "备注"].map((label) => <TableHead key={label}>{label}</TableHead>)}</TableRow></TableHeader><TableBody>{targets.length === 0 ? <TableRow><TableCell colSpan={6} className="h-24 text-center text-muted-foreground">请选择服务</TableCell></TableRow> : targets.map((target) => <TableRow key={target.id}><TableCell><Checkbox checked={selectedTargets.includes(target.id)} onCheckedChange={(checked) => setSelectedTargets((current) => checked ? [...current, target.id] : current.filter((id) => id !== target.id))} /></TableCell><TableCell>{target.id}</TableCell><TableCell><Badge variant={target.status === "running" ? "success" : target.status === "error" ? "destructive" : "secondary"}>{target.status || "未知"}</Badge></TableCell><TableCell>{target.host}</TableCell><TableCell>{target.port}</TableCell><TableCell>{target.comment || "-"}</TableCell></TableRow>)}</TableBody></Table></CardContent></Card><Card><CardHeader><div className="flex items-center justify-between"><CardTitle>部署日志</CardTitle><Badge variant={sseState === "connected" ? "success" : "warning"}>{stateLabels[sseState]}</Badge></div></CardHeader><CardContent>{sseState !== "connected" && <Alert className="mb-3">{deploying ? "日志连接正在恢复，部署提交后将继续执行。" : "日志连接未就绪，确认部署后会先尝试恢复连接。"}</Alert>}<div ref={logRef} className="h-[340px] overflow-auto rounded-md border bg-muted/50 p-4 font-mono text-xs leading-6 text-foreground">{logs.length ? logs.map((log, index) => <div key={`${index}-${log}`}>{log}</div>) : <span className="text-muted-foreground">暂无日志</span>}</div></CardContent></Card></div></div>
    <Dialog open={showEnvironment} onOpenChange={setShowEnvironment}>
      <DialogContent>
        <DialogHeader><DialogTitle>更新环境变量 · {selected?.serviceName}</DialogTitle></DialogHeader>
        <div className="max-h-60 overflow-auto text-sm">{chosen.map(t => <p key={t.id}>{t.host}:{t.port} · {t.serviceEnvironment == null ? "未配置，跳过" : t.serviceEnvironment.trim() ? "同步已保存配置" : "清空托管变量"}</p>)}</div>
        <label className="flex items-center gap-2 text-sm"><Checkbox checked={restart} onCheckedChange={v => setRestart(v === true)} />更新后重启正在运行的服务</label>
        {!restart && <p className="text-sm">配置将在下次启动时生效。</p>}
        <DialogFooter><Button variant="outline" onClick={() => setShowEnvironment(false)}>取消</Button><Button disabled={!canAct || !chosen.some(t => t.serviceEnvironment != null)} onClick={() => void syncEnvironment()}>确认更新</Button></DialogFooter>
      </DialogContent>
    </Dialog>
    <Dialog open={showPublish} onOpenChange={setShowPublish}><DialogContent><DialogHeader><DialogTitle>发布说明</DialogTitle></DialogHeader><div className="space-y-4"><label className="flex items-start gap-2 text-sm"><Checkbox checked={fastMode} onCheckedChange={(checked) => setFastMode(checked === true)} /><span>使用快速发布模式（按需校验内容，仅更新变化文件）</span></label><label className="flex items-start gap-2 text-sm"><Checkbox checked={notify} disabled={!selected?.wecomWebhookKey} onCheckedChange={(checked) => setNotify(checked === true)} /><span>发送企业微信通知{selected?.wecomWebhookKey ? "" : "（请先在服务配置中填写机器人Key）"}</span></label>{selectedTargets.length > 1 && <fieldset className="space-y-2">
        <legend className="text-sm font-medium">滚动发布</legend>
        <div className="grid grid-cols-2 gap-3">
          <label className="space-y-1 text-sm">并发准备
            <select className="block h-9 w-full rounded-md border bg-background px-2" value={prepareConcurrency} onChange={e => setPrepareConcurrency(Number(e.target.value))}>
              {[1, 2, 3, 4, 6, 8, 12, 16].map(n => <option key={n} value={n}>最多 {n} 台</option>)}
            </select>
          </label>
          <label className="space-y-1 text-sm">每批切换
            <select className="block h-9 w-full rounded-md border bg-background px-2" value={deployConcurrency} onChange={e => setDeployConcurrency(Number(e.target.value))}>
              {Array.from({length: Math.min(selectedTargets.length, 16)}, (_, i) => i+1).map(n => <option key={n} value={n}>{n} 台</option>)}
            </select>
          </label>
        </div>
        <p className="text-xs text-muted-foreground">同批服务可能同时停机。任一目标失败后停止后续批次，旧版 Agent 不支持自动回滚。</p>
      </fieldset>}<Textarea rows={4} placeholder="请输入发布说明" value={comment} onChange={(event) => setComment(event.target.value)} /></div><DialogFooter><Button variant="outline" onClick={() => setShowPublish(false)}>取消</Button><Button disabled={deploying} onClick={() => { setShowPublish(false); void publish() }}>{deploying ? "部署中..." : "确认发布"}</Button></DialogFooter></DialogContent></Dialog>
  </div>
}
