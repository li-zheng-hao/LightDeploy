import { useEffect, useState } from "react"

type Toast = { id: number; title: string; tone: "success" | "error" | "info" }
let nextId = 1
let listeners: Array<(toast: Toast) => void> = []

export const toast = {
  success(title: string) { emit({ title, tone: "success" }) },
  error(title: string) { emit({ title, tone: "error" }) },
  info(title: string) { emit({ title, tone: "info" }) },
}
function emit(input: Omit<Toast, "id">) { const item = { ...input, id: nextId++ }; listeners.forEach((listener) => listener(item)) }

export function Toaster() {
  const [items, setItems] = useState<Toast[]>([])
  useEffect(() => { const listener = (item: Toast) => { setItems((current) => [...current, item]); window.setTimeout(() => setItems((current) => current.filter((toastItem) => toastItem.id !== item.id)), 3500) }; listeners.push(listener); return () => { listeners = listeners.filter((entry) => entry !== listener) } }, [])
  return <div className="fixed right-4 top-4 z-[100] flex w-[min(360px,calc(100vw-2rem))] flex-col gap-2">{items.map((item) => <div key={item.id} className={`rounded-md border bg-card px-4 py-3 text-sm shadow-lg ${item.tone === "error" ? "border-destructive text-destructive" : item.tone === "success" ? "border-primary text-primary" : "border-border text-foreground"}`}>{item.title}</div>)}</div>
}
