import { useEffect, useState } from "react"
import dayjs from "dayjs"
import { getDeployHistoryPageList, type HistoryResponse } from "@/api/deploy"
import { getServiceList, type DeployService } from "@/api/service"
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Button } from "@/components/ui/button"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"

export default function DeployHistory() {
  const [rows, setRows] = useState<HistoryResponse[]>([]); const [services, setServices] = useState<DeployService[]>([]); const [serviceId, setServiceId] = useState<string>("all"); const [page, setPage] = useState(1); const [total, setTotal] = useState(0); const pageSize = 10
  const fetchData = async () => { const response = await getDeployHistoryPageList(page, pageSize, serviceId === "all" ? null : Number(serviceId)); setRows(response.data.data || []); setTotal(response.data.total || 0) }
  useEffect(() => { getServiceList().then((response) => setServices(response.data)); }, [])
  useEffect(() => { void fetchData() }, [page, serviceId])
  const maxPage = Math.max(1, Math.ceil(total / pageSize))
  return <Card><CardHeader><div className="flex flex-wrap items-center justify-between gap-3"><CardTitle>部署历史</CardTitle><Select value={serviceId} onValueChange={(value) => { setServiceId(value); setPage(1) }}><SelectTrigger className="w-80"><SelectValue placeholder="请选择服务" /></SelectTrigger><SelectContent><SelectItem value="all">全部服务</SelectItem>{services.map((service) => <SelectItem key={service.id} value={String(service.id)}>{service.groupName} - {service.serviceName} ({service.environment || "默认环境"})</SelectItem>)}</SelectContent></Select></div></CardHeader><CardContent><Table><TableHeader><TableRow>{["ID", "服务名", "环境", "部署时间", "备注"].map((label) => <TableHead key={label}>{label}</TableHead>)}</TableRow></TableHeader><TableBody>{rows.length === 0 ? <TableRow><TableCell colSpan={5} className="h-24 text-center text-muted-foreground">暂无部署记录</TableCell></TableRow> : rows.map((row) => <TableRow key={row.id}><TableCell>{row.id}</TableCell><TableCell className="font-medium">{row.serviceName}</TableCell><TableCell>{row.environment}</TableCell><TableCell>{dayjs(row.deployTime).format("YYYY-MM-DD HH:mm:ss")}</TableCell><TableCell>{row.comment || "-"}</TableCell></TableRow>)}</TableBody></Table><div className="mt-4 flex items-center justify-between text-sm text-muted-foreground"><span>共 {total} 条记录</span><div className="flex gap-2"><Button variant="outline" size="sm" disabled={page <= 1} onClick={() => setPage((value) => value - 1)}>上一页</Button><span className="px-2 py-1">{page} / {maxPage}</span><Button variant="outline" size="sm" disabled={page >= maxPage} onClick={() => setPage((value) => value + 1)}>下一页</Button></div></div></CardContent></Card>
}
