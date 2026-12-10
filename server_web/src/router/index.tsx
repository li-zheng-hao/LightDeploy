import { HashRouter, Route, Routes } from "react-router-dom"
import MainLayout from "@/layout/MainLayout"
import Home from "@/views/Home"
import About from "@/views/About"
import Deploy from "@/views/Deploy"
import DeployHistory from "@/views/DeployHistory"
import ServiceConfig from "@/views/ServiceConfig"
import ServerManagement from "@/views/ServerManagement"
import AgentUpdate from "@/views/AgentUpdate"

function NotFound() { return <div className="rounded-lg border border-dashed bg-card p-12 text-center"><h1 className="text-xl font-semibold">页面不存在</h1><p className="mt-2 text-sm text-muted-foreground">请从左侧导航选择功能。</p></div> }
export default function AppRouter() { return <HashRouter><Routes><Route element={<MainLayout />}><Route path="/" element={<Home />} /><Route path="/about" element={<About />} /><Route path="/deploy" element={<Deploy />} /><Route path="/history" element={<DeployHistory />} /><Route path="/service-config" element={<ServiceConfig />} /><Route path="/server-management" element={<ServerManagement />} /><Route path="/agent-update" element={<AgentUpdate />} /><Route path="*" element={<NotFound />} /></Route></Routes></HashRouter> }
