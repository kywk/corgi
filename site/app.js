// Corgi Official Website — Interactive Preview, Responsive Drawer & Bilingual i18n (en default + zh-TW)

const LOCALE_KEY = 'corgi.site.locale';

const DICT = {
  en: {
    'doc.title': 'Corgi — Enterprise Agent Gateway (A2A v1.0 & MCP)',
    'a11y.skip': 'Skip to main content',
    'a11y.langSwitch': 'Language switcher',
    'nav.core': 'Core Value',
    'nav.workbench': 'Workbench',
    'nav.architecture': 'Architecture',
    'nav.quickstart': 'Quick Start',
    'nav.demo': 'Live Demo',
    'hero.badge1': 'Enterprise Agent Gateway',
    'hero.badge2': 'On-Premises HA',
    'hero.badge3': 'A2A v1.0 · MCP',
    'hero.title': 'Govern every enterprise AI agent from one gateway',
    'hero.lead': 'Let business apps discover and invoke approved AI agents safely—without scattering credentials, skipping reviews, or losing cost visibility. Corgi unifies multi-tenant authorization, dual-review publishing, A2A v1.0 & MCP routing, and signed execution receipts while keeping LLM API keys outside the gateway.',
    'hero.ctaDemo': 'Launch Live Demo',
    'hero.ctaPreview': 'Interactive Workbench',
    'hero.ctaQuickstart': 'Quick Start',
    'hero.metricsAria': 'Key specifications',
    'hero.m1Label': 'Access Scope',
    'hero.m2Label': 'Open Protocols',
    'hero.m2Value': 'A2A HTTP/JSON-RPC/SSE · Project MCP',
    'hero.m3Label': 'Consumer SDKs',
    'hero.artAlt': 'Corgi Agent Gateway architecture illustration: business APIs, code, and data flow through Corgi Gateway for identification, authorization, and routing to upstream agents.',
    'hero.artCaption': 'Identify → Authorize → Route. Metrics shown in the illustration are visual only; live telemetry and pending approvals appear inside the Admin Workbench.',
    'cv.eyebrow': 'Core Value',
    'cv.title': 'Replace fragmented agent scripts with verifiable gateway governance',
    'cv.desc': 'As teams adopt AI agents across departments, ad-hoc integrations quickly become hard to secure, audit, and budget. Corgi puts clear boundaries between governance and model inference.',
    'cv.painBadge': "Today's Pain Points",
    'cv.painTitle': 'What breaks when agents connect without a gateway',
    'cv.p1Title': 'Fragmented agent access & shared keys',
    'cv.p1Desc': 'Apps hardcode upstream agent URLs and share long-lived tokens across teams. Rotating one credential breaks multiple services, and knowing an endpoint ID leaks cross-project data.',
    'cv.p2Title': 'Unverified changes & silent drift',
    'cv.p2Desc': 'Prompts, skills, and upstream endpoints change in production without peer review. Teams discover broken contracts or unapproved tools only after customer tasks fail.',
    'cv.p3Title': 'Blind execution & runaway budgets',
    'cv.p3Desc': 'When delegated tasks time out or loop, operators lack live queue visibility, slot throttling, project-level cost caps, or cryptographic proof of what actually ran.',
    'cv.solBadge': "Corgi's Solution",
    'cv.solTitle': 'Centralize authorization, dual review, and routing—keep LLMs outside',
    'cv.c1Title': 'Multi-tenant access & Subproject isolation',
    'cv.c1Desc': 'Manage Access Clients, scoped API Keys, and per-project grants in one place. Single-layer Subprojects inherit parent approvals while strictly isolating tasks and receipts.',
    'cv.c1Tag2': 'Isolated Subprojects',
    'cv.c1Tag3': 'Role-Based Access',
    'cv.c2Title': 'Dual-review publishing & version locking',
    'cv.c2Desc': 'Requesters cannot approve their own releases. Attached Skills and Harnesses lock to immutable published revisions, and Direct Agent Cards are monitored for drift.',
    'cv.c2Tag2': 'Card Drift Checks',
    'cv.c2Tag3': 'Version Revocation',
    'cv.c3Title': 'Standard A2A v1.0, MCP & safe delegation',
    'cv.c3Desc': 'Serve Agent Cards, A2A HTTP/JSON-RPC/SSE streams, and project MCP endpoints. Foremen delegate to approved crew members with loop protection and input-required slot release.',
    'cv.c4Title': 'Live monitoring, 4-tier budgets & audit trails',
    'cv.c4Desc': 'Watch live slot occupancy, P95 response time, and task retries across projects and agents. Every admin change and budget check commits inside a single transactional audit log.',
    'cv.c4Tag2': '4-Tier Budgets',
    'cv.boundaryAria': 'Gateway responsibility boundary',
    'cv.ownBadge': 'Corgi Handles',
    'cv.ownDesc': 'Multi-tenant authorization, dual-review publishing, A2A/MCP routing, slot & lease recovery, Ed25519 execution receipts, live telemetry, and transactional audit logs.',
    'cv.extBadge': 'Kept Outside',
    'cv.extDesc': 'Never proxies LLM inference calls, never stores LLM API keys, and never maintains model pricing tables—upstream agents connect to your existing LLM Gateway via corgi-bridge or direct routes.',
    'wb.eyebrow': 'UI / UX Preview',
    'wb.title': 'Explore the Corgi Admin Workbench',
    'wb.desc': "Built with Corgi's production --rail sidebar, scope switcher, responsive tables, and dual-review flows. Try switching tabs, changing projects, or approving a pending release below—or launch the full synthetic Live Demo.",
    'wb.syntheticBadge': 'Synthetic Data',
    'wb.openDemo': 'Open Live Demo',
    'wb.railAria': 'Admin sidebar preview',
    'wb.navOverview': 'Overview',
    'wb.groupAi': 'AI Management',
    'wb.navAgents': 'Upstream Agents',
    'wb.navReviews': 'Dual Review',
    'wb.groupMon': 'Monitoring',
    'wb.navMonitor': 'Live Monitor',
    'wb.actor': 'workspace admin · demo',
    'wb.selectLabel': 'Switch demo project',
    'wb.wsPrefix': 'Workspace:',
    'wb.wsName': 'Platform Ops',
    'wb.projAlpha': 'Project: Doc Analysis (alpha)',
    'wb.projQa': 'Project: QA Suite (qa-suite)',
    'wb.quickFind': 'Quick Jump',
    'wb.ovTitle': 'Overview',
    'wb.gwHealthy': 'Gateway Healthy',
    'wb.execSummary': 'Execution Summary (Last 24h)',
    'wb.execUnit': 'Unit: tasks · Denominator: completed tasks',
    'wb.kpi1': 'External Calls',
    'wb.kpi1Sub': 'incl. 186 subproject tasks',
    'wb.kpi2': 'Success Rate',
    'wb.kpi3': 'P95 Latency',
    'wb.kpi3Sub': 'Reassign rate 1.2%',
    'wb.kpi4': 'Online Slots',
    'wb.kpi4Sub': '0 tasks queued',
    'wb.actionNeeded': 'Needs Attention',
    'wb.actionSub': 'Pending tasks for this workspace and project',
    'wb.taskReview': 'Pending My Review',
    'wb.rev1Short': 'Publish Agent · doc-summarizer',
    'wb.rev1Meta': 'Lin · 28m ago · 2 skills attached',
    'wb.rev2Short': 'Enable Group · review-crew',
    'wb.rev2Meta': 'Chen · 2h ago · 3 crew workers',
    'wb.taskKeys': 'Keys Expiring in 30d',
    'wb.keyMeta': 'Expires in 12 days · Platform Ops',
    'wb.taskOffline': 'Offline Agents',
    'wb.offlineClear': 'All published outbound agents are online.',
    'wb.endpointsTitle': 'Client Endpoints (Demo)',
    'wb.endpointsSub': 'Live targets depend on project discovery grants',
    'wb.epCatalog': 'Catalog',
    'wb.epMcp': 'Project MCP',
    'wb.epJwks': 'JWKS Keys',
    'wb.agTitle': 'Upstream Agents',
    'wb.agDesc': 'Separates publication state from runtime connectivity while tracking pinned versions and Agent Card parity.',
    'wb.agCount': '4 agents (demo)',
    'wb.agColName': 'Name & Alias',
    'wb.agColConn': 'Mode / Role',
    'wb.agColPub': 'Published',
    'wb.agColRun': 'Runtime',
    'wb.agColMounts': 'Mounts & Card',
    'wb.ag1Name': 'Doc Summarizer Foreman',
    'wb.ag1Conn': 'Outbound · Manager',
    'wb.ag1Run': 'Online (6/8 slots)',
    'wb.ag1Mounts': '2 skills v1.4 · OK',
    'wb.ag2Name': 'Clause Reviewer',
    'wb.ag2Conn': 'Outbound · Worker',
    'wb.ag2Run': 'Online (4/6 slots)',
    'wb.ag2Mounts': '1 Harness v2.1 · OK',
    'wb.ag3Name': 'Compliance Checker',
    'wb.ag3Conn': 'Direct · Worker',
    'wb.ag3Run': 'Card Drifted',
    'wb.ag3Mounts': 'cardDrifted audited',
    'wb.ag4Name': 'Summarizer Candidate',
    'wb.ag4Run': 'Online (4/4 slots)',
    'wb.ag4Mounts': '2 new skills pending',
    'wb.stPublished': 'Published',
    'wb.stPending': 'Pending Review',
    'wb.rvTitle': 'Dual Review',
    'wb.rvDesc': 'Requesters cannot approve their own changes; approving atomically updates the discovery catalog. Click below to test.',
    'wb.rvReset': 'Reset Demo State',
    'wb.rv1Title': 'Publish Agent: doc-summarizer',
    'wb.rv1Desc': 'Requester: Engineer Lin · Rev v3 · Mount diff: +pdf-extract@1.2, cite-format@2.0',
    'wb.rv2Title': 'Enable Group: review-crew',
    'wb.rv2Desc': 'Requester: Lead Chen · Members: clause-reader, compliance-direct (keep approved mounts)',
    'wb.rvApprove': 'Approve',
    'wb.rvReject': 'Reject',
    'wb.rvPendingState': 'Pending',
    'wb.rvApprovedState': 'Approved',
    'wb.rvRejectedState': 'Rejected',
    'wb.mnTitle': 'Live Monitoring & Task History',
    'wb.mnDesc': 'Inspect live queues and wait times first, then trace attempt reassignments and signed receipts.',
    'wb.mnBadge': 'Pipeline: events → facts → rollups',
    'wb.mnColId': 'Task ID',
    'wb.mnColTarget': 'Target',
    'wb.mnColTry': 'Attempts & Reassignment',
    'wb.mnColDur': 'Duration',
    'wb.mnColStatus': 'Outcome & Receipt',
    'wb.mn1Try': 'Attempt 2 succeeded (reassigned after lease timeout)',
    'wb.mn2Try': 'Attempt 1 · Resumed after input-required slot release',
    'wb.mn3Try': 'Attempt 1 · Running',
    'ar.eyebrow': 'Architecture & Deployment Roles',
    'ar.title': 'One binary, four deployment roles, zero HA friction',
    'ar.desc': 'Corgi ships three binaries: corgi-gateway, corgi-bridge, and the corgi CLI. Start small with --mode=all, or scale control-plane, data-plane, and worker roles independently over PostgreSQL HA, Redis HA, and S3/MinIO.',
    'ar.flowAria': 'Corgi system data flow',
    'ar.col1Badge': 'Downstream Consumers',
    'ar.col1Title': 'Business Apps & AI Clients',
    'ar.col1Li1': 'Go / Node.js / Java SDKs and corgi CLI',
    'ar.col1Li2': 'Workspace API Key + ETag catalog discovery',
    'ar.col1Li3': 'A2A v1.0 HTTP/JSON-RPC/SSE & Project MCP',
    'ar.col1Li4': 'Offline Ed25519 verification for receipt/v1',
    'ar.col2Title': 'Control Plane · Data Plane · Worker',
    'ar.col2Li1': 'Workspace ⊃ Project ⊃ Subproject authorization',
    'ar.col2Li2': 'Dual review, 4-tier budgets, and lease recovery',
    'ar.col2Li3': 'Redis HA atomic slots · PostgreSQL HA audit log',
    'ar.col2Li4': 'Outbound WebSocket/Long-Poll tunnel & MinIO artifacts',
    'ar.col3Badge': 'Upstream Agents',
    'ar.col3Title': 'Direct & Outbound Runtimes',
    'ar.col3Li1': 'Direct: trusted allowlist + AES-256-GCM key rotation',
    'ar.col3Li2': 'Outbound: corgi-bridge mcp / a2a-proxy',
    'ar.col3Li3': 'Ready examples for OpenCode, Pi, Hermes & Freehand',
    'ar.col3Li4': 'Connect directly to your enterprise LLM Gateway',
    'ar.modesTitle': 'Deployment Roles',
    'ar.modesSub': 'Every role exposes /healthz and /readyz',
    'ar.mColFlag': 'Flag',
    'ar.mColRole': 'Primary Responsibilities',
    'ar.mColUse': 'Best Suited For',
    'ar.mDefault': 'Default',
    'ar.m1Role': 'Runs control plane, data plane, and background workers together',
    'ar.m1Use': 'Single-node evaluation, local dev, or compact 2-node HA',
    'ar.m2Role': 'OpenAPI 3.1 REST, Admin UI, catalog, subprojects, and outbound tunnels',
    'ar.m2Use': 'Isolating admin traffic and long-lived outbound agent links',
    'ar.m3Role': 'Agent Cards, A2A HTTP/JSON-RPC/SSE, and project MCP endpoints',
    'ar.m3Use': 'Horizontal scaling by business request throughput',
    'ar.m4Role': 'Lease reaper, webhook delivery, card drift checks, and rollups',
    'ar.m4Use': 'Dedicated background scheduling with health checks only',
    'qs.eyebrow': 'Quick Start',
    'qs.title': 'Start locally in three steps, or try the Live Demo first',
    'qs.desc': 'No setup required to explore the Admin Workbench in Live Demo. When you are ready to run your own Gateway, run Flyway migrations and start corgi-gateway—detailed SDK and production guides live in the repository.',
    'qs.codeHead': 'Shell · Migrate & Launch Gateway',
    'qs.s1Title': '1. Launch Gateway',
    'qs.s1Desc': 'Migrate schema and boot --mode=all.',
    'qs.s2Title': '2. Connect an Agent',
    'qs.s2Desc': 'Attach Direct endpoints or corgi-bridge, then approve via Dual Review.',
    'qs.s3Title': '3. Call via SDK or MCP',
    'qs.s3Desc': 'Use Go, Node.js, or Java SDKs with offline receipt/v1 verification.',
    'qs.docsTitle': 'Repository Guides & Contracts',
    'qs.docsDesc': 'Full SDK snippets, frozen v1 OpenAPI contracts, and HA cluster topologies are maintained in the repo.',
    'qs.d1Title': 'Consumer & SDK Integration Guide',
    'qs.d1Desc': 'Go, Node.js, and Java SDKs, A2A SSE streaming, and offline receipt verification',
    'qs.d2Title': 'Upstream Agents & corgi-bridge Guide',
    'qs.d2Desc': 'Direct/Outbound setup, foreman delegation, and OpenCode / Pi / Hermes examples',
    'qs.d3Title': 'Frozen OpenAPI 3.1 Contract (v1)',
    'qs.d3Desc': 'Single source of truth for Admin REST, agent discovery, and subprojects',
    'qs.d4Title': 'On-Premises HA Deployment & SPEC.md',
    'qs.d4Desc': 'Multi-node role topology, Flyway migrations, key rotation, and architecture spec',
    'common.copy': 'Copy',
    'footer.copy': 'On-premises enterprise Agent Gateway · Visual system aligned with Corgi DESIGN.md.',
    'footer.aria': 'Footer links',
  },
  'zh-TW': {
    'doc.title': 'Corgi — 企業級 Agent Gateway（A2A v1.0 & MCP）',
    'a11y.skip': '跳到主要內容',
    'a11y.langSwitch': '語言切換',
    'nav.core': '核心價值',
    'nav.workbench': '工作台預覽',
    'nav.architecture': '部署架構',
    'nav.quickstart': '快速開始',
    'nav.demo': '線上展示',
    'hero.badge1': '企業級 Agent Gateway',
    'hero.badge2': '地端高可用',
    'hero.badge3': 'A2A v1.0 · MCP',
    'hero.title': '在單一閘道集中治理企業 AI Agent 的授權、覆核與路由',
    'hero.lead': '讓業務服務安全探索並呼叫核准的 AI Agent，不再四散憑證、繞過審查或失去成本追蹤。Corgi 集中管理多租戶授權、雙人覆核發布、A2A v1.0 與 MCP 路由及簽章執行回條，並將所有 LLM 金鑰留在閘道之外。',
    'hero.ctaDemo': '開啟線上展示',
    'hero.ctaPreview': '互動預覽管理台',
    'hero.ctaQuickstart': '快速開始',
    'hero.metricsAria': '核心規格摘要',
    'hero.m1Label': '範圍模型',
    'hero.m2Label': '開放協定',
    'hero.m2Value': 'A2A HTTP / JSON-RPC / SSE · 專案 MCP',
    'hero.m3Label': '三語消費端 SDK',
    'hero.artAlt': 'Corgi Agent Gateway 架構插畫：左側業務 API、程式碼與資料庫經由 Corgi Gateway 完成識別、授權與路由，分派至右側多個上游 Agent。',
    'hero.artCaption': 'Identify → Authorize → Route。插畫內數值僅作視覺示意，實際執行指標與覆核狀態於管理台總覽呈現。',
    'cv.eyebrow': '核心價值',
    'cv.title': '以可驗證的閘道治理，取代零散的 Agent 串接腳本',
    'cv.desc': '當各部門開始導入 AI Agent，各自為政的串接很快會造成安全、稽核與預算破口。Corgi 清楚切分閘道治理與外部模型推論。',
    'cv.painBadge': '現況痛點',
    'cv.painTitle': '缺少集中閘道時，團隊每天面臨哪些問題？',
    'cv.p1Title': '存取零散且憑證共用',
    'cv.p1Desc': '業務系統各自寫死上游 Agent 網址並共用長期 Token，輪替一把金鑰就牽動多個服務，知道端點 ID 也可能越權存取其他專案。',
    'cv.p2Title': '未經覆核的異動與版本漂移',
    'cv.p2Desc': 'Prompt、技能或上游端點在未經同儕覆核下直接上線，直到實際任務失敗才發現規格漂移或掛載未審工具。',
    'cv.p3Title': '執行黑箱與成本失控',
    'cv.p3Desc': '子任務逾時或反覆重試時，維運團隊看不到即時排隊、槽位占用與專案預算上限，也缺少可離線驗證的執行證據。',
    'cv.solBadge': 'Corgi 解法',
    'cv.solTitle': '集中授權、雙人覆核與標準路由，把模型留在外部',
    'cv.c1Title': '多租戶授權與 Subproject 隔離',
    'cv.c1Desc': '統一管理 Access Client、API Key 與逐專案授權。單層子專案繼承母案核准目標，同時嚴格隔離任務與簽章回條。',
    'cv.c1Tag2': '單層子專案',
    'cv.c1Tag3': 'RBAC 角色分權',
    'cv.c2Title': '雙人覆核發布與版本鎖定',
    'cv.c2Desc': '申請人不能核准自己的發布申請。掛載的 Skill 與 Harness 鎖定不可變版本，並定期檢查 Direct Agent Card 是否漂移。',
    'cv.c2Tag2': 'Card 漂移比對',
    'cv.c2Tag3': '版本撤銷警示',
    'cv.c3Title': '標準 A2A v1.0、MCP 與安全委派',
    'cv.c3Desc': '提供標準 Agent Card、A2A SSE 串流與專案 MCP 端點。支援深度上限與防循環的工頭／工班委派，並於等待補件時釋放槽位。',
    'cv.c4Title': '即時監控、四層預算與交易式稽核',
    'cv.c4Desc': '追蹤即時槽位、P95 耗時與改派歷程。四層任務／成本預算搭配 Ed25519 receipt/v1，所有異動與稽核在同一交易完成。',
    'cv.c4Tag2': '四層預算配額',
    'cv.boundaryAria': '設計邊界聲明',
    'cv.ownBadge': 'Corgi 負責',
    'cv.ownDesc': '多租戶授權、雙人覆核發布、A2A／MCP 標準路由、槽位與租約回收、Ed25519 執行回條簽章、即時監控與交易式稽核。',
    'cv.extBadge': '刻意留在外部',
    'cv.extDesc': '不代理 LLM 推論請求、不保存 LLM API Key、不維護模型費率表；上游 Agent 透過 corgi-bridge 或直連企業既有 LLM Gateway。',
    'wb.eyebrow': 'UI／UX 預覽',
    'wb.title': '實際管理台工作空間預覽',
    'wb.desc': '沿用 Corgi 專案實際的 --rail 深色側欄、範圍切換、響應式表格與雙人覆核流程。可於下方切換頁籤與專案，或開啟完整合成資料線上展示。',
    'wb.syntheticBadge': '合成示範資料',
    'wb.openDemo': '開啟線上展示',
    'wb.railAria': '管理台範例側欄',
    'wb.navOverview': '總覽',
    'wb.groupAi': 'AI 管理',
    'wb.navAgents': '上游 Agent',
    'wb.navReviews': '雙人覆核',
    'wb.groupMon': '監控與分析',
    'wb.navMonitor': '即時監控',
    'wb.actor': 'workspace admin · 示範帳號',
    'wb.selectLabel': '切換示範專案',
    'wb.wsPrefix': '工作區：',
    'wb.wsName': '平台營運部',
    'wb.projAlpha': '專案：文件分析（alpha）',
    'wb.projQa': '專案：品質檢查（qa-suite）',
    'wb.quickFind': '快速前往',
    'wb.ovTitle': '總覽',
    'wb.gwHealthy': 'Gateway 正常',
    'wb.execSummary': '執行概況（近 24 小時）',
    'wb.execUnit': '單位：任務數 · 分母為已結束任務',
    'wb.kpi1': '外部呼叫任務',
    'wb.kpi1Sub': '含 186 筆子專案委派',
    'wb.kpi2': '任務成功率',
    'wb.kpi3': 'P95 回應耗時',
    'wb.kpi3Sub': '改派率 1.2%',
    'wb.kpi4': '在線外連槽位',
    'wb.kpi4Sub': '佇列等待 0 件',
    'wb.actionNeeded': '需要處理',
    'wb.actionSub': '工作區與目前專案的待辦提醒',
    'wb.taskReview': '待我覆核',
    'wb.rev1Short': '發布上游 Agent · doc-summarizer',
    'wb.rev1Meta': '林工程師，28 分鐘前 · 掛載 2 項技能',
    'wb.rev2Short': '啟用群組 · review-crew',
    'wb.rev2Meta': '陳主管，2 小時前 · 含 3 位工班',
    'wb.taskKeys': '30 天內到期的 Key',
    'wb.keyMeta': '12 天後到期 · 平台營運部',
    'wb.taskOffline': '離線的上游 Agent',
    'wb.offlineClear': '已發布的外連 Agent 都在線上。',
    'wb.endpointsTitle': '用戶端呼叫網址（示範端點）',
    'wb.endpointsSub': '實際可用目標請以消費端探索目錄為準',
    'wb.epCatalog': '探索目錄',
    'wb.epMcp': '專案 MCP',
    'wb.epJwks': '驗簽 JWKS',
    'wb.agTitle': '上游 Agent',
    'wb.agDesc': '分開顯示發布狀態與執行狀態，並追蹤掛載版本與 Agent Card 一致性。',
    'wb.agCount': '共 4 筆（示範）',
    'wb.agColName': '名稱與別名',
    'wb.agColConn': '連線／角色',
    'wb.agColPub': '發布狀態',
    'wb.agColRun': '執行狀態',
    'wb.agColMounts': '掛載與 Card 檢查',
    'wb.ag1Name': '文件摘要工頭',
    'wb.ag1Conn': 'Outbound · 工頭',
    'wb.ag1Run': '在線（6/8 槽）',
    'wb.ag1Mounts': '2 技能 v1.4 · 正常',
    'wb.ag2Name': '合約條款分析員',
    'wb.ag2Conn': 'Outbound · 工班',
    'wb.ag2Run': '在線（4/6 槽）',
    'wb.ag2Mounts': '1 Harness v2.1 · 正常',
    'wb.ag3Name': '合規查核服務',
    'wb.ag3Conn': 'Direct · 工班',
    'wb.ag3Run': 'Card 已漂移',
    'wb.ag3Mounts': 'cardDrifted 稽核已記錄',
    'wb.ag4Name': '新版摘要測試',
    'wb.ag4Run': '在線（4/4 槽）',
    'wb.ag4Mounts': '新增 2 項技能待審',
    'wb.stPublished': '已發布',
    'wb.stPending': '待覆核',
    'wb.rvTitle': '雙人覆核',
    'wb.rvDesc': '申請人不能核准自己的申請；核准後原子更新消費端探索目錄。點擊按鈕可體驗狀態回饋。',
    'wb.rvReset': '重設示範狀態',
    'wb.rv1Title': '發布上游 Agent：doc-summarizer',
    'wb.rv1Desc': '申請人：林工程師 · 目標版本 v3 · 掛載異動：新增 pdf-extract@1.2、cite-format@2.0',
    'wb.rv2Title': '啟用群組：review-crew',
    'wb.rv2Desc': '申請人：陳主管 · 成員：clause-reader、compliance-direct（保留已核准掛載）',
    'wb.rvApprove': '核准',
    'wb.rvReject': '退回',
    'wb.rvPendingState': '待覆核',
    'wb.rvApprovedState': '已核准',
    'wb.rvRejectedState': '已退回',
    'wb.mnTitle': '即時監控與任務歷程',
    'wb.mnDesc': '先看佇列與最久等待，再看嘗試改派與簽章回條。',
    'wb.mnBadge': '單向彙總：events → facts → rollups',
    'wb.mnColId': '任務 ID',
    'wb.mnColTarget': '發布目標',
    'wb.mnColTry': '嘗試次數與改派',
    'wb.mnColDur': '耗時',
    'wb.mnColStatus': '狀態與回條',
    'wb.mn1Try': '第 2 次成功（第 1 次租約逾時改派）',
    'wb.mn2Try': '第 1 次 · 等待補件釋放槽位後續接',
    'wb.mn3Try': '第 1 次 · 執行中',
    'ar.eyebrow': '部署角色與系統架構',
    'ar.title': '單一執行檔、四種部署角色，地端高可用零負擔',
    'ar.desc': '專案提供 corgi-gateway、corgi-bridge 與 corgi CLI 三支執行檔。小型環境直接以 --mode=all 啟動；高可用環境可依角色水平擴充，共享 PostgreSQL HA、Redis HA 與 S3／MinIO。',
    'ar.flowAria': 'Corgi 系統資料流',
    'ar.col1Badge': '消費端（Downstream）',
    'ar.col1Title': '業務服務與 AI Agent',
    'ar.col1Li1': 'Go / Node.js / Java SDK 與 corgi CLI',
    'ar.col1Li2': 'Workspace API Key + ETag 目錄探索',
    'ar.col1Li3': 'A2A v1.0 HTTP / JSON-RPC / SSE · 專案 MCP',
    'ar.col1Li4': '離線驗證 Ed25519 receipt/v1 與 Card 簽章',
    'ar.col2Title': '控制面 · 資料面 · Worker',
    'ar.col2Li1': 'Workspace ⊃ Project ⊃ Subproject 授權邊界',
    'ar.col2Li2': '雙人覆核發布、四層預算、租約回收',
    'ar.col2Li3': 'Redis HA 原子槽位 · PostgreSQL HA 交易稽核',
    'ar.col2Li4': 'Outbound 反向通道與 MinIO 成果保存',
    'ar.col3Badge': '上游（Upstream）',
    'ar.col3Title': 'Direct 與 Outbound Agent',
    'ar.col3Li1': 'Direct：受信任內網白名單 + AES-256-GCM 憑證輪替',
    'ar.col3Li2': 'Outbound：corgi-bridge mcp / a2a-proxy',
    'ar.col3Li3': 'OpenCode · Pi · Hermes · Freehand 開箱範例',
    'ar.col3Li4': '自行直連企業既有 LLM Gateway 執行推理',
    'ar.modesTitle': '部署角色對照',
    'ar.modesSub': '四種模式均提供 /healthz 與 /readyz',
    'ar.mColFlag': '參數',
    'ar.mColRole': '核心職責',
    'ar.mColUse': '適用情境',
    'ar.mDefault': '預設',
    'ar.m1Role': '同時執行控制面、資料面與背景工作',
    'ar.m1Use': '單機評估、開發測試或中小型雙節點 HA',
    'ar.m2Role': 'OpenAPI 3.1 REST、管理台 UI、探索、子案與 Outbound 反向通道',
    'ar.m2Use': '隔離管理流量與長連線外連通道',
    'ar.m3Role': 'Agent Card、A2A HTTP／JSON-RPC／SSE 與專案 MCP 入口',
    'ar.m3Use': '依業務請求量獨立水平擴展',
    'ar.m4Role': '租約回收、Webhook 投遞、Agent Card 漂移比對與監控彙總',
    'ar.m4Use': '專責背景排程，HTTP 僅開放健康檢查',
    'qs.eyebrow': '快速開始',
    'qs.title': '三步驟本機啟動，或先開啟線上展示體驗',
    'qs.desc': '想先體驗操作介面可直接點擊線上展示；若要自架 Gateway，執行 Flyway 遷移後即可啟動 corgi-gateway，完整三語 SDK 與 HA 設定請見儲存庫指南。',
    'qs.codeHead': 'Shell · 遷移資料庫並啟動 Gateway',
    'qs.s1Title': '1. 啟動 Gateway',
    'qs.s1Desc': '執行 Flyway 遷移並啟動 --mode=all。',
    'qs.s2Title': '2. 接入上游 Agent',
    'qs.s2Desc': '設定直連或 corgi-bridge，並完成雙人覆核發布。',
    'qs.s3Title': '3. 透過 SDK 或 MCP 呼叫',
    'qs.s3Desc': '使用 Go / Node.js / Java SDK 並離線驗證 receipt/v1。',
    'qs.docsTitle': '儲存庫指南與契約文件',
    'qs.docsDesc': '完整三語 SDK 範例、凍結的 v1 OpenAPI 契約與地端高可用部署手冊皆收錄於專案內。',
    'qs.d1Title': '消費端與三語 SDK 串接指南',
    'qs.d1Desc': 'Go、Node.js 與 Java SDK、A2A SSE 串流及離線驗簽流程',
    'qs.d2Title': '上游 Agent 與 corgi-bridge 指南',
    'qs.d2Desc': 'Direct／Outbound 接入、工頭委派與 OpenCode / Pi / Hermes 範例',
    'qs.d3Title': '凍結的 OpenAPI 3.1 契約（v1）',
    'qs.d3Desc': '管理台 REST、探索目錄與子專案佈建的唯一契約來源',
    'qs.d4Title': '地端 HA 部署與系統規格（SPEC.md）',
    'qs.d4Desc': '多節點角色拓撲、Flyway 遷移序列、金鑰輪替與完整架構規格',
    'common.copy': '複製',
    'footer.copy': '地端高可用企業級 Agent Gateway · 視覺語彙同步自專案管理台 DESIGN.md。',
    'footer.aria': '頁尾連結',
  },
};

const DEMO_SCOPES = {
  alpha: {
    caption: {
      en: 'Scope: Platform Ops / Doc Analysis (alpha) · Synthetic preview data',
      'zh-TW': '範圍：平台營運部 / 文件分析（alpha） · 以下為合成示範資料',
    },
    tasks: '1,428',
    rate: '99.4%',
    p95: { en: '4.82 s', 'zh-TW': '4.82 秒' },
    slots: '18 / 24',
    catalog: 'https://gateway.example.com/v1/projects/alpha/agents',
    mcp: 'https://gateway.example.com/v1/projects/alpha/mcp',
  },
  qa: {
    caption: {
      en: 'Scope: Platform Ops / QA Suite (qa-suite) · Synthetic preview data',
      'zh-TW': '範圍：平台營運部 / 品質檢查（qa-suite） · 以下為合成示範資料',
    },
    tasks: '612',
    rate: '98.7%',
    p95: { en: '3.15 s', 'zh-TW': '3.15 秒' },
    slots: '9 / 12',
    catalog: 'https://gateway.example.com/v1/projects/qa-suite/agents',
    mcp: 'https://gateway.example.com/v1/projects/qa-suite/mcp',
  },
};

let currentLocale = 'en';
try {
  if (localStorage.getItem(LOCALE_KEY) === 'zh-TW') currentLocale = 'zh-TW';
} catch {
  // ignore storage errors
}

const t = (key) => DICT[currentLocale][key] ?? DICT.en[key] ?? key;

// 1. Toast Notification
const toastEl = document.querySelector('[data-toast]');
let toastTimer = null;

function showToast(message) {
  if (!toastEl) return;
  toastEl.textContent = message;
  toastEl.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = window.setTimeout(() => {
    toastEl.hidden = true;
  }, 3000);
}

// 2. Responsive Topbar Navigation (<= 960px drawer with Escape focus restore)
function initNavbar() {
  const toggle = document.getElementById('nav-toggle');
  const nav = document.getElementById('site-nav');
  if (!toggle || !nav) return;

  const narrow = window.matchMedia('(max-width: 960px)');

  function syncNav() {
    const isNarrow = narrow.matches;
    nav.hidden = isNarrow;
    toggle.setAttribute('aria-expanded', 'false');
    toggle.setAttribute('aria-label', currentLocale === 'zh-TW' ? '開啟主導覽' : 'Open navigation menu');
  }

  syncNav();
  narrow.addEventListener('change', syncNav);

  toggle.addEventListener('click', () => {
    const expanded = toggle.getAttribute('aria-expanded') === 'true';
    toggle.setAttribute('aria-expanded', String(!expanded));
    nav.hidden = expanded;
    if (!expanded) {
      nav.querySelector('a, button')?.focus();
    }
  });

  nav.addEventListener('click', (event) => {
    if (!narrow.matches) return;
    if (event.target instanceof Element && event.target.closest('a')) {
      nav.hidden = true;
      toggle.setAttribute('aria-expanded', 'false');
    }
  });

  document.addEventListener('keydown', (event) => {
    if (event.key === 'Escape' && narrow.matches && !nav.hidden) {
      nav.hidden = true;
      toggle.setAttribute('aria-expanded', 'false');
      toggle.focus();
    }
  });

  document.addEventListener('click', (event) => {
    if (!narrow.matches || nav.hidden) return;
    if (event.target instanceof Node && !toggle.contains(event.target) && !nav.contains(event.target)) {
      nav.hidden = true;
      toggle.setAttribute('aria-expanded', 'false');
    }
  });
}

// 3. Bilingual Switcher (en default + zh-TW)
function syncScopeDisplay() {
  const wb = document.querySelector('[data-workbench]');
  if (!wb) return;
  const projectSelect = wb.querySelector('[data-wb-project]');
  const key = projectSelect?.value === 'qa' ? 'qa' : 'alpha';
  const scope = DEMO_SCOPES[key];

  const caption = wb.querySelector('[data-scope-caption]');
  if (caption) caption.textContent = scope.caption[currentLocale];

  const tasksEl = wb.querySelector('[data-kpi="tasks"]');
  const rateEl = wb.querySelector('[data-kpi="rate"]');
  const p95El = wb.querySelector('[data-kpi="p95"]');
  const slotsEl = wb.querySelector('[data-kpi="slots"]');
  if (tasksEl) tasksEl.textContent = scope.tasks;
  if (rateEl) rateEl.textContent = scope.rate;
  if (p95El) p95El.textContent = scope.p95[currentLocale];
  if (slotsEl) slotsEl.textContent = scope.slots;

  const catalogEl = wb.querySelector('[data-endpoint="catalog"]');
  const mcpEl = wb.querySelector('[data-endpoint="mcp"]');
  if (catalogEl) catalogEl.textContent = scope.catalog;
  if (mcpEl) mcpEl.textContent = scope.mcp;
}

function syncReviewBadges() {
  const wb = document.querySelector('[data-workbench]');
  if (!wb) return;
  for (const el of wb.querySelectorAll('[data-review-status]')) {
    const state = el.getAttribute('data-review-state') || 'pending';
    if (state === 'approved') el.textContent = t('wb.rvApprovedState');
    else if (state === 'rejected') el.textContent = t('wb.rvRejectedState');
    else el.textContent = t('wb.rvPendingState');
  }
}

function applyLocale(locale) {
  currentLocale = locale === 'zh-TW' ? 'zh-TW' : 'en';
  document.documentElement.lang = currentLocale === 'zh-TW' ? 'zh-Hant-TW' : 'en';
  document.title = t('doc.title');

  try {
    localStorage.setItem(LOCALE_KEY, currentLocale);
  } catch {
    // ignore storage errors
  }

  document.querySelectorAll('[data-i18n]').forEach((el) => {
    const key = el.getAttribute('data-i18n');
    if (key && DICT[currentLocale][key]) {
      el.textContent = DICT[currentLocale][key];
    }
  });

  document.querySelectorAll('[data-i18n-aria]').forEach((el) => {
    const key = el.getAttribute('data-i18n-aria');
    if (key && DICT[currentLocale][key]) {
      el.setAttribute('aria-label', DICT[currentLocale][key]);
    }
  });

  document.querySelectorAll('[data-i18n-alt]').forEach((el) => {
    const key = el.getAttribute('data-i18n-alt');
    if (key && DICT[currentLocale][key]) {
      el.setAttribute('alt', DICT[currentLocale][key]);
    }
  });

  document.querySelectorAll('[data-i18n-label]').forEach((el) => {
    const key = el.getAttribute('data-i18n-label');
    if (key && DICT[currentLocale][key]) {
      el.setAttribute('data-label', DICT[currentLocale][key]);
    }
  });

  document.querySelectorAll('.locale-btn').forEach((btn) => {
    const active = btn.getAttribute('data-locale') === currentLocale;
    btn.classList.toggle('active', active);
    btn.setAttribute('aria-pressed', String(active));
  });

  const toggle = document.getElementById('nav-toggle');
  if (toggle) {
    toggle.setAttribute('aria-label', currentLocale === 'zh-TW' ? '開啟主導覽' : 'Open navigation menu');
  }

  syncScopeDisplay();
  syncReviewBadges();
}

function initLocaleSwitcher() {
  document.querySelectorAll('.locale-btn').forEach((btn) => {
    btn.addEventListener('click', () => {
      applyLocale(btn.getAttribute('data-locale'));
    });
  });
}

// 4. Interactive Workbench Preview
function initWorkbench() {
  const wb = document.querySelector('[data-workbench]');
  if (!wb) return;

  const tabs = Array.from(wb.querySelectorAll('[data-wb-view]'));
  const panels = Array.from(wb.querySelectorAll('[data-wb-panel]'));

  function selectView(viewName) {
    for (const tab of tabs) {
      tab.setAttribute('aria-selected', String(tab.dataset.wbView === viewName));
    }
    for (const panel of panels) {
      panel.hidden = panel.dataset.wbPanel !== viewName;
    }
  }

  for (const tab of tabs) {
    tab.addEventListener('click', () => {
      if (tab.dataset.wbView) selectView(tab.dataset.wbView);
    });
  }

  const projectSelect = wb.querySelector('[data-wb-project]');
  if (projectSelect) {
    projectSelect.addEventListener('change', () => {
      syncScopeDisplay();
      const label = projectSelect.options[projectSelect.selectedIndex]?.text || '';
      showToast(currentLocale === 'zh-TW' ? `已切換示範範圍：${label}` : `Switched demo scope: ${label}`);
    });
  }

  const reviewList = wb.querySelector('[data-review-list]');
  const resetBtn = wb.querySelector('[data-reset-reviews]');

  function updatePendingCount() {
    if (!reviewList) return;
    const pending = reviewList.querySelectorAll('[data-review-state="pending"]').length;
    const pill = wb.querySelector('[data-pending-count]');
    const badge = wb.querySelector('[data-pending-badge]');
    if (pill) {
      pill.textContent = String(pending);
      pill.hidden = pending === 0;
    }
    if (badge) {
      badge.textContent = String(pending);
      badge.className = pending > 0 ? 'badge badge-warn' : 'badge badge-good';
    }
  }

  if (reviewList) {
    reviewList.addEventListener('click', (event) => {
      const btn = event.target instanceof Element ? event.target.closest('[data-review-action]') : null;
      if (!btn) return;
      const item = btn.closest('[data-review-id]');
      const statusEl = item?.querySelector('[data-review-status]');
      if (!item || !statusEl) return;

      const decision = btn.getAttribute('data-review-action');
      statusEl.setAttribute('data-review-state', decision === 'approved' ? 'approved' : 'rejected');
      if (decision === 'approved') {
        statusEl.textContent = t('wb.rvApprovedState');
        statusEl.className = 'badge badge-good';
        showToast(
          currentLocale === 'zh-TW'
            ? '示範覆核已核准：已模擬原子更新消費端探索目錄。'
            : 'Demo review approved: discovery catalog updated atomically.',
        );
      } else {
        statusEl.textContent = t('wb.rvRejectedState');
        statusEl.className = 'badge badge-bad';
        showToast(
          currentLocale === 'zh-TW'
            ? '示範覆核已退回：已保留草稿供申請人修正。'
            : 'Demo review rejected: draft kept for requester updates.',
        );
      }
      for (const actionBtn of item.querySelectorAll('[data-review-action]')) {
        actionBtn.setAttribute('disabled', 'true');
      }
      updatePendingCount();
    });
  }

  if (resetBtn && reviewList) {
    resetBtn.addEventListener('click', () => {
      for (const item of reviewList.querySelectorAll('[data-review-id]')) {
        const statusEl = item.querySelector('[data-review-status]');
        if (statusEl) {
          statusEl.setAttribute('data-review-state', 'pending');
          statusEl.textContent = t('wb.rvPendingState');
          statusEl.className = 'badge badge-warn';
        }
        for (const actionBtn of item.querySelectorAll('[data-review-action]')) {
          actionBtn.removeAttribute('disabled');
        }
      }
      updatePendingCount();
      showToast(currentLocale === 'zh-TW' ? '已重設雙人覆核示範狀態。' : 'Dual-review demo state reset.');
    });
  }
}

// 5. Copy Buttons
async function copyText(text) {
  if (navigator.clipboard?.writeText) {
    await navigator.clipboard.writeText(text);
    return true;
  }
  const ta = document.createElement('textarea');
  ta.value = text;
  ta.setAttribute('readonly', '');
  ta.style.position = 'fixed';
  ta.style.opacity = '0';
  document.body.append(ta);
  ta.select();
  const ok = document.execCommand('copy');
  ta.remove();
  return ok;
}

function initCopyButtons() {
  document.addEventListener('click', async (event) => {
    const btn = event.target instanceof Element ? event.target.closest('[data-copy-target], [data-copy-code]') : null;
    if (!btn) return;

    let text = '';
    const endpointKey = btn.getAttribute('data-copy-target');
    const codeId = btn.getAttribute('data-copy-code');

    if (endpointKey) {
      text = document.querySelector(`[data-endpoint="${endpointKey}"]`)?.textContent?.trim() || '';
    } else if (codeId) {
      text = document.getElementById(codeId)?.textContent?.trim() || '';
    }

    if (!text) return;
    try {
      await copyText(text);
      showToast(currentLocale === 'zh-TW' ? '已複製到剪貼簿。' : 'Copied to clipboard.');
    } catch {
      showToast(currentLocale === 'zh-TW' ? '無法存取剪貼簿，請手動選取複製。' : 'Clipboard unavailable; please copy manually.');
    }
  });
}

initNavbar();
initLocaleSwitcher();
initWorkbench();
initCopyButtons();
applyLocale(currentLocale);
