# React shadcn/ui Frontend Migration Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Replace the LightDeploy Vue/Naive UI frontend with a React/TypeScript/shadcn/ui frontend while preserving the existing API, routing, deployment, SSE logging, and build output.

**Architecture:** Keep the existing API modules and SSE client contract, add a React application shell with hash routing, and migrate each existing view into focused React components. shadcn/ui components are source-owned under `src/components/ui`; Tailwind remains the styling layer, and Vite continues writing to `server/static/dist`.

**Tech Stack:** React, TypeScript, Vite, React Router, Tailwind CSS v4, shadcn/ui, Radix primitives, Lucide icons, Axios, dayjs.

**Spec:** Approved in conversation on December 10, 2026.

## Global Constraints

- Preserve existing `/api` endpoints and response contracts.
- Preserve hash-based routes under `/ui` for the Go static host.
- Preserve deployment readiness and SSE replay behavior.
- Keep the Go server and `server/static/dist` integration unchanged.
- Keep destructive deployment actions behind the existing user confirmation flows.

---

### Task 1: Establish React and shadcn foundation

**Files:**
- Modify: `server_web/package.json`, `server_web/pnpm-lock.yaml`
- Modify: `server_web/vite.config.ts`, `server_web/tsconfig.app.json`, `server_web/index.html`
- Replace: `server_web/src/main.ts`, `server_web/src/App.vue`, `server_web/src/style.css`
- Create: `server_web/components.json`, `server_web/src/App.tsx`, `server_web/src/lib/utils.ts`
- Create: `server_web/src/components/ui/{button,card,input,label,textarea,select,checkbox,switch,badge,table,dialog,alert,progress,separator,skeleton,sonner}.tsx`

- [ ] Install React, router, icons, and shadcn dependencies.
- [ ] Configure React Vite plugin, aliases, Tailwind v4, and the existing output directory.
- [ ] Add the root React entry and global theme styles.
- [ ] Add the source-owned shadcn primitives required by migrated pages.
- [ ] Run the failing build to identify incomplete imports.

### Task 2: Preserve deployment session behavior

**Files:**
- Create: `server_web/src/views/deploymentSession.ts`
- Modify: `server_web/src/views/Deploy.test.mjs`

- [ ] Implement the tested readiness-gated deployment session.
- [ ] Keep unrelated service actions available while SSE is unavailable.
- [ ] Replay task snapshots before returning to the global SSE stream.
- [ ] Run the deployment tests and confirm green.

### Task 3: Add React layout and routing

**Files:**
- Create: `server_web/src/layout/MainLayout.tsx`, `server_web/src/config/menuConfig.tsx`
- Create: `server_web/src/router/index.tsx`
- Modify: `server_web/src/App.tsx`

- [ ] Add the responsive sidebar, grouped navigation, header, and footer.
- [ ] Use `HashRouter` to preserve static hosting behavior.
- [ ] Register all existing routes and an in-app not-found page.

### Task 4: Migrate dashboard and read-only pages

**Files:**
- Create: `server_web/src/views/Home.tsx`, `DeployHistory.tsx`, `ServerManagement.tsx`, `About.tsx`

- [ ] Preserve dashboard refresh, KPIs, status summary, environment distribution, and recent deployments.
- [ ] Preserve paginated history filtering by service.
- [ ] Preserve host-filtered server management.
- [ ] Add loading, empty, and error states with shadcn components.

### Task 5: Migrate service and target management

**Files:**
- Create: `server_web/src/views/ServiceConfig.tsx`

- [ ] Preserve service search, pagination, create, edit, and delete behavior.
- [ ] Preserve target list configuration and target create, edit, and delete behavior.
- [ ] Preserve validation for required fields and port ranges.
- [ ] Preserve existing API payloads, including Linux fields and WeCom settings.

### Task 6: Migrate deployment and agent management

**Files:**
- Create: `server_web/src/views/Deploy.tsx`, `AgentUpdate.tsx`
- Modify: `server_web/src/util/sse.ts`, `server_web/src/api/apiClient.ts`

- [ ] Preserve service/environment/group selection and target selection.
- [ ] Preserve deployment, install, start, stop, delete, log clearing, and history behavior.
- [ ] Preserve fast mode and WeCom notification defaults.
- [ ] Preserve agent pagination, lazy version loading, selection, confirmation, and upload.
- [ ] Replace the old Naive UI notification globals with a React toast bridge.

### Task 7: Remove Vue-only build surface and verify

**Files:**
- Delete: `server_web/src/**/*.vue` and Vue-only declarations/configuration
- Modify: `server_web/package.json`, `server_web/vite.config.ts`

- [ ] Remove Vue and Naive UI dependencies and plugins.
- [ ] Run all frontend tests.
- [ ] Run the production build and inspect `server/static/dist`.
- [ ] Start the frontend and use browser checks for dashboard, service config, deployment, history, and agent routes.
- [ ] Confirm no Vue runtime or missing asset errors remain.
