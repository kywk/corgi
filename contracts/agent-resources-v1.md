# Corgi Agent 資源 v1 契約

本契約說明平台與 Project 的 Agent 資源介面。[HTTP v1 OpenAPI](openapi-v1.json) 收錄路由、資料結構及 MCP 欄位。管理身分、時間、識別碼及 HTTP 共用格式沿用 [HTTP v1](http-v1.md#通用格式與身分)。

平台資源的 Project 適用政策、選擇及遷移見 [Agent 資源政策](agent-resource-policy.md)。受管 Project 的資源解析套用該契約，需新執行保證的任務另協商 [runtime manifest v2](agent-resource-runtime-v2.md)。資源正文與套件的版本發布仍走 B1–B5。

## B1 資源庫

### 身分與版本

- 集合 `C` 為 `/v1/admin/agent-resources` 或 `/v1/admin/projects/{project_id}/agent-resources`。單筆 `R` 為 `C/{resource_id}`。Gateway 依路徑定出 `scope`（`platform` 或 `project`）、`project_id` 與授權範圍。平台物件省略 `project_id`，Project 物件必帶該 Project ID。請求本文不接受這兩個欄位。
- `resource_id` 由 Gateway 建立，符合 v1 `Identifier`，在所有範圍全域唯一、不可重用且不透明。`scope`、`project_id` 與 `kind`（`harness` 或 `skill`）建立後固定。`slug`、`name` 與 `description` 為顯示欄位，可透過草稿修改並發布。同名同 slug 可以並存。永久引用為 `{resource_id,revision}`，其中 `revision` 為正整數 JSON number。
- `revision` 每個資源從 1 依序增加，只在發布成功時配置。`latest_revision` 為最近一次發布的版號，從未發布為 `0`，撤銷後仍保留該版號。`draft_version` 為每個資源獨立、單調遞增的正整數，建立為 1。每個資源最多一份開啟的草稿，發布後關閉。下一份草稿沿用計數器；`expected_draft_version:0` 只用於建立當下不存在的草稿，`base_revision` 必須等於 `latest_revision`。草稿完整更新用目前的 `draft_version`，競爭失敗時重讀後重送。

### 路由與 payload

| 方法與路徑 | 請求 | 成功回應 |
| --- | --- | --- |
| `GET C` | `kind?`、`status?`、`q?`、`limit?`、`cursor?` | `200 {resources:[AgentResource],next_cursor?}` |
| `POST C` | `{kind,settings,change_reason_code,idempotency_key}` | `201 {resource:AgentResource,draft:AgentResourceDraft}` |
| `GET R` | | `200 AgentResource` |
| `GET R/draft` | | `200 AgentResourceDraft`，無草稿回 `404 not_found` |
| `PUT R/draft` | `{base_revision,expected_draft_version,settings,change_reason_code}` | `200 AgentResourceDraft` |
| `POST R/draft/preflight` | `{expected_draft_version}` | `200 AgentResourcePreflight` |
| `POST R/draft/approve`、`POST R/draft/reject` | `{expected_draft_version,preflight_id}` | `200 AgentResourceReview` |
| `POST R/publish` | `{expected_draft_version,idempotency_key}` | `200 AgentResourceVersion` |
| `GET R/versions` | `limit?`、`before_revision?` | `200 {versions:[AgentResourceVersion],next_before_revision?}` |
| `GET R/versions/{revision}` | | `200 AgentResourceVersion` |
| `POST R/archive` | `{change_reason_code,idempotency_key}` | `200 AgentResource` |
| `POST R/versions/{revision}/revoke`（B5） | `{change_reason_code,idempotency_key}` | `200 AgentResourceVersion` |
| `GET R/usage`（B2） | `revision?`、`limit?`、`cursor?` | `200 AgentResourceUsagePage` |

`settings` 是完整的候選內容。B1 接收下例的欄位，B4 才允許 `package`。`slug` 符合 `^[a-z0-9][a-z0-9-]{0,127}$`。`name` 沿用 v1 `Label`，`description` 最多 2,048 個 UTF-8 位元組，可為空字串。`required_tools` 是最多 64 個互異的工具 `Identifier`，空陣列表示無需求。`change_reason_code` 與 `idempotency_key` 均沿用 v1 `Identifier`。

```json
{
  "kind": "harness",
  "settings": {
    "slug": "summary",
    "name": "摘要規則",
    "description": "適用於例行摘要。",
    "content_format": "text/plain",
    "text_body": "Summarize in three bullets.\n",
    "required_tools": []
  },
  "change_reason_code": "initial",
  "idempotency_key": "create-summary-1"
}
```

| 物件 | 欄位 |
| --- | --- |
| `AgentResource` | `resource_id,scope,project_id?,kind,slug,name,description,status,latest_revision,created_at,archive?`。`status` 為 `active` 或 `archived`。顯示欄位取最新發布版，首次發布前取目前草稿。封存後附 `archive`。 |
| `AgentResourceDraft` | `resource_id,base_revision,draft_version,settings,text_sha256,text_size_bytes,author,updated_at,change_reason_code,state,review_required,rudy_evidence_required?,preflight?,review?`。`state` 為 `draft`、`approved` 或 `rejected`。 |
| `AgentResourcePreflight` | `preflight_id,resource_id,base_revision,draft_version,at,review_required,blockers,rudy_evidence?`。`blockers` 是 `[{code,field?,limit_bytes?,actual_bytes?}]`，空陣列表示可以送審。 |
| `AgentResourceReview` | `resource_id,draft_version,preflight_id,actor,scope,at,decision,change_reason_code`。`decision` 為 `approved` 或 `rejected`，此處 `scope` 為既有 `AdminScope`（實際管理 grant）。 |
| `AgentResourceVersion` | `resource_id,revision,previous_revision,draft_version,slug,name,description,status,content_format,text_sha256,text_size_bytes,author,published_by,published_at,change_reason_code,settings?,review?,rudy_evidence?,revocation?,content_purged?`。第一版的 `previous_revision` 為 `0`。`status` 為 `published` 或 `revoked`。B5 已清理的版本帶 `content_purged:true`。 |
| `AgentResourceLifecycleRecord` | `actor,at,change_reason_code`。封存與撤銷保存第一次成功操作。 |

`author`、`published_by` 與 `actor` 使用 v1 `AdminActor`。`GET R/versions` 只回版本中繼資料。單版詳情與發布回應對可讀正文的身分附 `settings`，供比較版本。`POST C` 原子建立資源與 `base_revision:0` 的初始草稿。`PUT` 每次成功遞增草稿版號、清除舊預檢與覆核並恢復 `draft`。發布原子保存不可變設定、摘要、作者、發布者、適用的覆核及變更原因，並關閉草稿。

異動稽核沿用 v1 actor、scope 與結果，附 `resource_id`、`change_reason_code` 及適用的 `draft_version`、`revision`、`previous_revision`。動作為 `agent_resource.create`、`agent_resource.draft.update`、`agent_resource.draft.approve`、`agent_resource.draft.reject`、`agent_resource.publish`、`agent_resource.archive`、`agent_resource.attachment.upload`（B4）及 `agent_resource.revoke`（B5）。稽核、使用位置及載入紀錄只保存中繼資料。

集合預設回所有狀態。`kind` 與 `status` 精確比對，`q` 去除前後空白後以不分大小寫子字串比對 `slug`、`name`，最多 128 個 UTF-8 位元組且不可為空白。集合及使用位置使用不透明 `cursor`，下一頁沿用原範圍及篩選。集合依 `created_at` 由新到舊、同時間依 `resource_id` 遞增。版本依 `revision` 遞減，`before_revision` 為排除邊界。各清單 `limit` 預設 50，範圍 1–200。有下一頁才附下一頁欄位。

### 權限與發布

| 操作 | 可用身分與條件 |
| --- | --- |
| 平台資源管理 | 全域 `platform_admin`。 |
| Project 資源管理 | 涵蓋整個目標 Project 的 `platform_admin` 或 `project_admin`。單一 Workspace grant 無法管理 Project 資源庫。 |
| 唯讀稽核與維運 | `auditor`、`operator` 依相同資源範圍讀取集合、單筆及版本中繼資料。`auditor` 可查授權內的使用位置。`operator` 由任務查詢取得其範圍內的下發與載入資訊。草稿、正文與附件限具資源管理權的呼叫者。Workspace 內使用了平台資源時，授權管理者從 B2 的 Workspace 預覽查閱可選用版本，平台庫路徑仍需全域管理或唯讀 grant。 |

授權以本次經驗證的 grant 判斷，涵蓋列表、查詢、使用位置與附件。先驗角色及目標範圍，再驗資源、版號與附屬物件。憑證無效回 `401 unauthenticated`，角色不允許回 `403 forbidden`，角色可用但範圍不符或查無目標回 `404 not_found`。在 Project 路徑查別的 Project 或平台 ID 的回應與查無資源相同。

沿用既有 [發布治理](http-v1.md#配置治理與版本) 的有效開關及具名管理者判定。平台資源採全域 `enabled`，Project 資源採全域或該 Project 任一 `enabled`。治理生效的草稿建立、更新、預檢、覆核及發布需要具名管理者。所有套件草稿與發布也適用具名雙人覆核。舊草稿若在治理啟用前由非具名憑證建立，具名管理者須以 `PUT` 建立新的草稿版本並成為該受治理候選的作者。既有具名作者及該開啟草稿的所有具名編輯者均不可覆核。審查者須為具有該資源管理權的不同具名人員，Gateway 記錄實際使用的 grant，發布時重驗其有效性。發布者可為作者或有效審查者。

預檢綁定 `resource_id`、`base_revision`、`draft_version` 與有效治理和資產依賴。第一次預檢維持草稿版號。同一預檢重送可取回原結果。依賴或既有核准的有效性改變時，重跑預檢產生新的 `preflight_id`、遞增 `draft_version` 並清除舊覆核。覆核以目前的 `draft_version` 和 `preflight_id` 送出，僅接受一個決定，同一審查者重送相同決定回原結果。遭駁回須更新草稿。治理或套件發布需要當版無阻擋預檢與有效核准。適用 Rudy 門檻的純文字資源發布須附 `preflight_id` 且重驗必要案例，增加必要工具時也須有效核准。採原發布方式的其他純文字資源可直接發布，Gateway 仍驗證候選、依賴與既有核准。 [Rudy 發布必要案例](rudy-apply-v1.md#預檢覆核與發布)

`POST C`、發布、封存與撤銷的冪等鍵綁定已驗證呼叫者、HTTP 操作與路徑。比較解碼後的欄位值，JSON 屬性順序與空白無關，陣列順序有意義。成功結果及鍵在同一交易保存。相同內容重送時，Gateway 先重驗當下讀寫及具名身分，再回原狀態碼與本文。相同鍵改變內容回 `409 idempotency_conflict`。新鍵操作已封存資源或已撤銷版本，分別回 `409 resource_archived` 或 `409 resource_revoked`。封存、撤銷與發布以同一資源序列化，確保草稿鎖與治理檢查一致。

封存阻擋草稿異動、發布與新增引用，已存在的相同目標、欄位與固定版本可繼續解析與執行。發布新版本時，既有引用維持保存的版號。緊急撤銷可對已封存資源進行，需要範圍內的具名管理者與原因。被撤銷版本停止解析新送件及領件，排隊任務標記原因，執行中依原租約取消與回收流程處理。庫與任務的歷史中繼資料保留。回復使用新的配置發布，改指未撤銷且可引用的版本。

### 內容格式與錯誤

`content_format` 固定為 `text/plain`。`text_body` 是 JSON 字串解碼後的有效 UTF-8，禁止 NUL，資源及手寫 Skill 正文為 1–32,768 位元組。新欄位拒絕無效 UTF-8 及未配對的 JSON surrogate。保留換行、空白與 Unicode 原樣。`text_size_bytes` 計算解碼後原始 UTF-8 位元組。`text_sha256` 為相同位元組的 SHA-256，格式固定 64 個小寫十六進位字元。單次解析的有效指示與文字 Skill 正文總和最多 131,072 位元組，包含生效的舊手寫 `harness`、`domain_instructions`。按有序區塊加總正文位元組，先去重。舊 Skill ID 和 `background` 沿用原契約，維持原本派工與資料形狀。

錯誤使用 `{"error":{"code":"…","message":"…"}}`。適用時附 `field`（指向請求或解析結果的 RFC 6901 JSON Pointer）。`resource_content_too_large` 必附 `field`、`limit_bytes`，能取得完整大小時另附 `actual_bytes`。對解析總量，`field` 指向按輸出順序第一個超限項目，`actual_bytes` 是加入該項目後的累計量。預檢與預覽的 blocker 沿用同一個 `code` 及適用的欄位。錯誤訊息供人閱讀。

| HTTP 與 `code` | 條件 |
| --- | --- |
| `400 invalid_request` | 欄位、格式、路徑、游標、整數或清單無效。 |
| `403 forbidden`／`403 policy_denied` | 角色不足、自核或匿名做具名操作／已授權可見的選擇違反委派、工具或其他有效政策。 |
| `404 not_found` | 路徑或引用查無、超出授權範圍或租約內沒有該資產。 |
| `409 version_conflict` | 基準版、草稿版、預檢依賴或目標配置 revision 已變。 |
| `409 invalid_state` | 缺少當版預檢或有效核准、已駁回、或當前狀態不允許操作。 |
| `409 idempotency_conflict` | 同一操作鍵與先前接受的內容不符。 |
| `409 resource_reference_conflict` | 同一有效配置包含同資源的不同版號。 |
| `409 resource_archived`／`409 resource_revoked` | 嘗試新增已封存資源的引用或異動封存草稿／引用已撤銷的版號或重做已完成的撤銷。 |
| `409 stale_lease` | 以不符、過期、取消或已回收的租約取用資產或回報載入。 |
| `409 resource_digest_mismatch`／`409 resource_attachment_missing` | 上傳或回報摘要不符／已宣告資產尚未驗證或指定資產內容不存在。 |
| `413 resource_content_too_large` | 有效正文、解析後文字、單一資產、套件或派工附件的位元組上限超出。 |

## B2 引用、預覽與任務快照

### 配置擴充

以下例子定義公司 Agent 的選項與分配的自訂格式。每個設定物件的欄位均必填，引用及手寫 Skill 清單每欄最多 64 筆。寫入時提供整個物件。歷史與舊式寫入可省略擴充物件，更新保留當前的擴充配置。欄位本身不可為 `null`，可用所列的空值清除內容。現行 `harness`、`domain_instructions`、`skills` 的格式、授權及 `null` 語意照舊。舊 Skill 字串保留為識別碼。

公司 Agent 與其發布設定都在 `agent_resources` 使用以下物件。

```json
{
  "harness_refs": [{"resource_id":"ar-summary-a1","revision":1}],
  "allowed_harness_refs": [],
  "required_skill_refs": [{"resource_id":"ar-required-q2","revision":2}],
  "allowed_skill_refs": [{"resource_id":"ar-format-c3","revision":1}],
  "default_skill_refs": [{"resource_id":"ar-format-c3","revision":1}],
  "manual_skills": []
}
```

- 公司 Agent 的所有引用都指向平台資源。`harness_refs` 直接生效。`allowed_harness_refs` 供分配選取。`required_skill_refs` 固定啟用。`allowed_skill_refs` 只授權選用，`default_skill_refs` 是允許清單的精確 `{resource_id,revision}` 子集，並依自身順序當作繼承值。相同的必要 Skill 無需列入允許或預設清單。公司 `manual_skills` 是固定套用的手寫文字。
- 分配在 `customization.agent_resources` 保存自訂，在分配頂層保存平台設定的 `agent_resource_delegation`。四個分項開關預設皆為 `false`，另受既有 `allow_project_customization` 總開關約束。`harness_supplement` 管 `harness_refs` 及 `manual_harness`，`select_approved_skills` 管 `platform_skill_refs`，`use_project_skills` 管 `project_skill_refs`，`write_manual_skills` 管 `manual_skills`。有分項權限才可新增、替換或重新排序該項自訂。平台管理者可依現有 scope 設定開關，Project 管理者只能改獲委派的內容。分配配置生效時亦檢查同一組開關。
- 分配的 `harness_refs` 只可選公司 Agent 明列允許的同版平台 Harness 或本 Project 的 Harness。`platform_skill_refs:null` 繼承公司 Agent 的 `default_skill_refs`，`[]` 明確選擇零個選用平台引用，非空清單須是 `allowed_skill_refs` 的精確子集。`project_skill_refs` 只可選本 Project Skill，另行加在平台選用項目後。`manual_harness:""` 代表無新增的手寫補充。分配的明確零項不移除必要 Skill、公司手寫 Skill、Project 欄位或傳統 Skill ID。
- 手寫 Skill 為 `{manual_id,name,text_body,required_tools}`。`manual_id` 由呼叫者提供，符合 `Identifier` 且在同一份 `manual_skills` 內唯一。名稱沿用 `Label`。文字與工具欄位沿用資源本文約束，格式固定為 `text/plain`。正文隨設定 revision 保存，只有新建資源並改寫引用後，才取得跨設定可重用的資源 ID。

分配設定同時保存委派開關與自訂。

```json
{
  "allow_project_customization": true,
  "agent_resource_delegation": {
    "harness_supplement": true,
    "select_approved_skills": true,
    "use_project_skills": true,
    "write_manual_skills": false
  },
  "customization": {
    "domain_instructions": "使用專案核准的術語。",
    "skills": null,
    "agent_resources": {
      "harness_refs": [],
      "manual_harness": "",
      "platform_skill_refs": null,
      "project_skill_refs": [{"resource_id":"ar-qa-f4","revision":2}],
      "manual_skills": []
    }
  }
}
```

公司 Agent `POST`、`PATCH` 與 `CatalogReleaseSettingsInput` 接收頂層 `agent_resources`。分配 `PUT` 接收頂層 `agent_resource_delegation`，分配 `PATCH` 接收與傳統自訂欄位同層的 `agent_resources`。分配發布設定接收頂層 `agent_resource_delegation` 與 `customization.agent_resources`。公司 Agent、分配及其版本的讀取投影在同一位置回傳已保存的欄位。舊配置省略擴充欄位，解析的預設值為空清單、空字串、`platform_skill_refs:null` 及關閉的分項開關。

既有發布流程的基準 revision、預檢、具名作者與審查規則同樣套用。預檢列出新增的能力委派、有效引用、額外手寫項目，以及撤回會清除的欄位。開啟分項委派、新增或更換有效的引用、擴大允許清單或加入手寫 Skill 視為需核准的配置變更。關閉總開關時清除舊、新自訂並關閉四個分項，分項從 `true` 轉為 `false` 時清除對應的自訂。撤回平台 Skill 選擇權使該欄恢復 `null`（由平台設定預設）。省略擴充欄位的舊直接寫入若會無法表達地清除既有擴充設定，回 `409 version_conflict`。新版可明確送出 `agent_resource_delegation`，受治理的撤回走草稿並由預檢呈現影響。受管目標如既有契約仍須走發布流程。

### 解析與預覽

`POST /v1/admin/projects/{project_id}/workspaces/{workspace_id}/agents/{agent_id}/agent-resources/preview` 接收 `{agent_revision,assignment_revision,catalog?,assignment?}`。兩個修訂版欄位指定目前基準，`assignment_revision:0` 表示目標尚未分配，須附 `assignment`。`catalog`、`assignment` 分別使用擴充的兩種發布設定，兩者皆省略時預覽目前配置。候選設定不可為 `null`。修改候選需符合該欄位的發布權限，`catalog` 只供全域平台管理者。已知目標的授權與基準在解析前判斷，基準不符回 `409 version_conflict`。

結果為 `200 {platform_options,platform_skill_selection,blockers,resolution?,requirements?}`。`platform_options` 包含四個清單 `allowed_harness_refs`、`required_skill_refs`、`allowed_skill_refs`、`default_skill_refs`，項目為 `{ref,slug,name,status}`，`status` 為 `published`、`archived` 或 `revoked`，同時封存且撤銷時使用 `revoked`。`platform_skill_selection` 為 `inherit` 或 `explicit`。有語意錯誤時回可見的 `blockers` 而省略 `resolution` 與 `requirements`。不可見的引用只以 `not_found` 與該欄位置回報。有效時回空 `blockers` 及解析結果。範圍內有配置管理權可讀取正文，唯讀任務或稽核投影依後述規則。

預覽、送件、版本試跑及工作流子任務共用下列解析順序。子任務仍受父任務既有範圍限制，試跑仍受既有受管路由與替身工具限制。

1. 依序合成平台 `harness_refs`、公司 `harness`、分配 `harness_refs`、分配 `domain_instructions`、分配 `manual_harness`。空的傳統文字及手寫補充省略。
2. 接續放入必要 Skill、平台繼承或明確選用的 Skill、Project Skill、公司 `manual_skills`、分配 `manual_skills`。各欄按陣列順序。傳統 Skill ID 依原規則在 `skills` 欄下發。相同的固定引用出現多次時使用第一次；有效配置內同一資源選到不同版本時回報 `resource_reference_conflict`，不自動選版。必要性與信任層級由第一次出現的位置決定。允許清單可保存同一資源的多個可選版本，未生效的選項不占執行大小。
3. 每筆來源記錄 `trust:platform` 或 `trust:project`。公司目錄、必要引用及繼承的預設為 `platform`。Workspace 設定、明確選項與手寫補充為 `project`，即使明確選項的來源資源屬平台。共同使用現行設定與當前權限驗證引用、工具與大小。`required_tools` 只能核對既有 Agent 核准與 Project 當前政策的交集。新增引用時連同選用清單檢查版號，新增分配繼承舊來源也算新增引用。封存後可保留同一目標、同一配置欄位與相同版號。撤銷版禁止生效。

`AgentResourceResolution` 為 `{manifest_version:1,resolver_version:1,agent_revision,assignment_revision,manifest_sha256,resolved_text_size_bytes,attachments_size_bytes,entries}`。`entries` 是整份配置的合成順序，每筆 `AgentResourceEntry` 如下。解析最多 128 筆，超過回 `invalid_request`，文字或資產超量按前述錯誤處理。`requirements` 為 `{manifest_version:1,content_formats:["text/plain"],min_resolved_text_bytes,packages}`，`packages` 依解析順序列 `{ref,host_type,package_sha256}`。有效的純舊配置在預覽仍可有解析結果，送件維持原快照、派工及欄位格式。

| 項目欄位 | 值與出現條件 |
| --- | --- |
| `kind,source,trust,required` | `kind` 為 `harness` 或 `skill`。`source` 為 `platform_resource`、`project_resource`、`catalog_harness`、`assignment_domain_instructions`、`assignment_harness`、`catalog_manual_skill` 或 `assignment_manual_skill`。`required` 僅對 `required_skill_refs` 為 `true`。 |
| `ref?`、`manual_id?`、`name?` | 兩個 `*_resource` 來源必附 `ref:{resource_id,revision}`；兩個手寫 Skill 來源必附 `manual_id`。這四種來源都附顯示用 `name`。其餘省略。 |
| `content_format,text_size_bytes,text_sha256,required_tools` | 文字格式及正文的位元組、摘要與工具需求。傳統文字等無需求的項目使用 `[]`。 |
| `text_body?`、`package?` | 正文授權後可見。套件項目附 B4 `package`。沒有有效租約的投影省略每筆附件的 `asset_id`。 |

`manifest_sha256` 計算固定序列的 SHA-256。首列為 `corgi-agent-resource-manifest-v1`，第二列為 `resolver_version`、`agent_revision`、`assignment_revision`、`entries` 筆數。各筆依序用一列，欄位依序為 `kind`、`source`、`trust`、`required`（`0`／`1`）、`ref.resource_id`、`ref.revision`、`manual_id`、`text_size_bytes`、`text_sha256`、`package.sha256`、`required_tools` 筆數及依陣列順序添加的各個工具 ID。缺席欄位用空字串，整數為十進位無前導零。列內欄位以單一 TAB 分隔，每列含結尾 LF，所有位元組為 ASCII。使用原始正文摘要承接 UTF-8。任務、attempt、租約憑證及 `asset_id` 不進入摘要。相同設定 revision 的預覽、內建 Worker、外部 MCP 與重試 attempt 對應同一摘要。

送件成功在原交易保存 Agent／分配 revision、有效權限、來源順序及已解析的正文或不可變內容位址。沿用原任務的冪等鍵、快照與重試語意。派工、續租及資產取用再驗即時政策、撤銷與授權範圍。`GET /v1/admin/tasks/{id}/agent-configuration` 的 `snapshot` 與 `current` 可附 `agent_resources:AgentResourceResolution`。`snapshot` 為原快照；`current` 可解析時回現況，遇到阻擋則可附 `agent_resource_blockers:[AgentResourceProblem]`。任務設定查詢只提供中繼資料，省略 `text_body` 與 `asset_id`。清理後沿用 `snapshot_purged`，保留來源及摘要。確認配置存在不代表已下發或已載入。

### 使用位置

`GET R/usage` 根據資源及選用的 `revision` 查目前已發布配置直接保存的引用。指定的 revision 須存在。回應為 `{usage:[{ref,target,target_revision,fields}],total,next_cursor?}`。`target` 沿用 `ReleaseTarget`，公司 Agent 只含 `agent_id`，分配另有 `project_id` 與 `workspace_id`。`fields` 為該版在發布 `settings` 相對位置的 JSON Pointer 陣列，照設定欄位及陣列順序。每個 `(target,ref)` 一筆。依 `(project_id,workspace_id,agent_id,ref.revision)` 遞增排序，省略的範圍以空字串排序。Gateway 先按使用位置的 grant 過濾，再計算 `total` 並分頁。繼承不新增直接引用紀錄，歷史任務用任務設定查詢。

## B3 節點協商、領件與載入

### 能力與派工

HTTP 原有 `register` 及 `heartbeat` 的成功回應可附 `X-Corgi-Agent-Resources: 1`。升級的節點可先以舊格式註冊，收到此標頭後才在下次心跳提供新欄位；部署已知 Gateway 支援時可在註冊直接帶入。新欄位 `agent_resource_capabilities` 為 `{manifest_versions:[1],content_formats:["text/plain"],max_resolved_text_bytes,package_hosts?,ready_packages?}`。`max_resolved_text_bytes` 是 1–131,072 的整數。B3 文字節點省略或使用空的 B4 陣列。`register` 省略或傳 `null` 表示未協商，`heartbeat` 省略沿用、`null` 清除。能力以 `NodeHeartbeat.agent.agent_resource_capabilities` 回報 Gateway 接受的值，未協商時省略。節點仍需符合已核發的 Project／Workspace、路由、能力與既有政策。管理端 `Node` 可回同一欄位供維運。

只有需要新內容的工作回傳 `WorkAssignment.agent_resources`，且只派發給已協商正確 manifest 版號、支援格式及至少所需文字容量的節點。套件亦須有該範圍、固定版號與摘要的就緒紀錄。符合傳統派工條件的節點若都缺相符的新能力或套件，任務在佇列回 `agent_resources_not_ready` 原因，指定領件沿用 `204`。純舊任務維持原形狀，可由任一原本合格的節點執行。已協商能力降低導致原租約不再相容時，沿用既有取消及回收流程，原因為 `policy_revoked`。取消訊息保持原精簡形狀。

`WorkAssignment.agent_resources` 為 `AgentResourceManifest`，與前述解析結果同形，所有有效正文內嵌，附件另附租約範圍的 `asset_id`。接收端依清單順序與 `trust` 套用。清單已有傳統指示的區塊，因此接收端只從清單套用這些區塊一次，傳統 `skills` 繼續作為識別碼。接收端按實際 HTTP／stdio 編碼處理 JSON 長度，131,072 位元組限制的是解碼後的生效正文。能力及摘要也用於 register／heartbeat 對帳，同一 attempt 和租約回同一組 manifest 與資產識別碼。

### 載入回報

`POST /v1/nodes/{node_id}/attempts/{attempt_id}/agent-resources/loaded` 使用原節點 Bearer token。請求為 `{lease_version,event_id,manifest_sha256,status,error_code?}`，成功回 `200 {attempt_id,event_id,manifest_sha256,status,error_code?,reported_at}`。`event_id` 是節點產生的 `Identifier`。`status` 為 `loaded` 或 `failed`。`failed` 必附 `error_code`，可用 `digest_mismatch`、`asset_unavailable`、`unsupported_format`、`package_not_ready` 或 `load_failed`，`loaded` 省略此欄。所有回報均使用該租約收到的 `manifest_sha256`，即使節點核對實際內容時發現摘要不符。

Gateway 先驗證 node 憑證、attempt 歸屬、當前租約及存取政策。活躍租約才可重送回報；同 `(node_id,attempt_id,lease_version,event_id)` 同內容回原收據，改內容回 `409 idempotency_conflict`。每個 attempt 綁定一個已接受的終局載入回報，另一個事件 ID 回 `409 invalid_state`。無 manifest 的 attempt 回 `409 invalid_state`。租約取消、過期、換版或回收回 `409 stale_lease`。

節點載入前核對文字及所需資產摘要，只有成功載入才開始使用該配置。載入失敗按既有 attempt 流程停止並回收。載入收據記錄宿主回報，不增加 tool 或 model 權限，也不取代 finish。`GET /v1/admin/tasks/{id}/agent-configuration` 可回頂層 `agent_resource_deliveries:[{attempt_id,node_id,dispatched_at,loaded_event?}]`，依下發時間與 attempt ID 遞增。`AdminTask` 可回最新 attempt 的 `agent_resource_delivery`，維運投影只含上述中繼資料。下發紀錄由 Gateway 在首次成功指派時記下；`loaded_event` 只有收到回報才出現。

### 外部 Worker MCP

`corgi_worker_check_in` 保留 `{}` 操作及原回應。支援內容的客戶端可附 `{agent_resource_capabilities:{manifest_versions:[1],content_formats:["text/plain"],max_resolved_text_bytes,package_hosts?}}`。轉接器以客戶端、部署設定及 Gateway 三者的交集協商並在 `ready` 的結果中回同形的 `agent_resource_capabilities`。未協商時省略。客戶端不提供 `ready_packages`，就緒資訊取自部署者管理的安裝清單。以相同參數重送取得原報到收據，變更參數需開始新工作階段。

`corgi_worker_claim` 仍使用 `{}`，只在成功協商的新內容工作附 `assignment.agent_resources`。manifest 與 HTTP 相同，轉接器保存 `lease_version`、node token 及取用附件的 HTTP 端點。`corgi_worker_resources_loaded` 的 `arguments` 為 `{attempt_id,event_id,manifest_sha256,status,error_code?}`，成功 `structuredContent` 使用 HTTP 收據格式。轉接器只代理目前工作階段的 attempt，並附原 `lease_version`。錯誤沿用 MCP `isError`、`code` 及 `retryable` 結構。`resource_digest_mismatch` 為 `retryable:false`，暫時連線失敗沿用 `gateway_unavailable`。資產取用由部署綁定的轉接器處理。領件、取消與其他工具依原契約。[Worker MCP v1](worker-mcp-v1.md)

## B4 套件與附件

`settings.package` 只用於 `kind:skill`，包含 `{host_type,entrypoint,version,sha256,attachments}`。`host_type` 及 `version` 為 `Identifier`，後者是套件自己的版號標示。附件陣列為 `[{path,size_bytes,sha256}]`，1–16 筆，單檔 1–8,388,608 位元組，每套件附件總和最多 33,554,432 位元組。單一解析結果最多 64 筆附件，總和最多 67,108,864 位元組，同一摘要多個路徑按各自的大小計入。計數超限回 `invalid_request`，位元組超限回 `resource_content_too_large`。資源的文字正文仍必填並受文字限制。

`path` 與 `entrypoint` 為最長 255 字元的 ASCII 相對路徑。`/` 分隔各段，每段符合 `^[A-Za-z0-9_][A-Za-z0-9._-]{0,127}$`。禁止重複路徑與檔案／目錄前綴碰撞，比對不分 ASCII 大小寫。`entrypoint` 必須精確等於一筆附件 `path`。每筆附件為一份普通檔原始位元組，安裝拒絕符號連結、硬連結及越界路徑。每個附件 `sha256` 對該檔原始位元組計算，摘要相同的項目須宣告相同長度。宿主部署者只啟用核准的 `host_type` 與 `entrypoint` 組合。

`package.sha256` 綁定套件設定與附件。以 SHA-256 計算下列 ASCII 列序列，欄位以單一 TAB 分隔，各列含結尾 LF，數字用無前導零的十進位。附件與工具皆依設定陣列順序。Gateway 重新計算摘要，核對資產後才允許發布。

| 列 | 內容 |
| --- | --- |
| 1 | `corgi-agent-resource-package-v1` |
| 2 | `host_type`、`entrypoint`、`version`、`text_sha256` |
| 3 | `tools`、`required_tools` 筆數 |
| 後續各工具一列 | 工具 ID |
| 附件表頭 | `attachments`、`attachments` 筆數 |
| 後續各附件一列 | `path`、`size_bytes`、`sha256` |

| 方法與路徑 | 請求與成功回應 |
| --- | --- |
| `PUT R/draft/attachments/{sha256}` | `expected_draft_version` 必填 query。上傳的 `application/octet-stream` 必須符合目前草稿所宣告的大小與摘要。成功回 `204`，相同位元組在目前草稿重送仍回 `204`。上傳不改變草稿版號。 |
| `GET R/versions/{revision}/attachments/{sha256}` | 具資源管理權可取得固定已發布版本中的附件。回 `200 application/octet-stream`。撤銷的版本保留供已授權的管理查驗。 |
| `GET /v1/nodes/{node_id}/attempts/{attempt_id}/agent-resources/attachments/{asset_id}` | `lease_version` 必填 query、Node Bearer token。回 `200 application/octet-stream`。 |

二進位傳輸採原始全文，不接受 Range 及變更位元組的 Content-Encoding。成功下載帶 `Content-Length` 與 `Cache-Control: no-store`。先驗 scope、狀態，再檢查具名草稿或不可變版本的附件索引。上傳結束時原子重驗草稿版號後綁定內容。如宣告的內容尚未上傳，發布預檢會有 `resource_attachment_missing`。執行下載的 `asset_id` 由 Gateway 為授權 attempt 的附件配置，換 attempt 即換 ID，僅能在原 node、attempt、租約版本、Project／Workspace、資源撤銷及現行政策均符合時取用。其他 attempt 或跨範圍回 `404 not_found`，已取消或過期租約回 `409 stale_lease`。摘要本身沒有下載授權。MCP 轉接器負責依租約取用所需資料及驗證，宿主安裝及執行入口仍由部署管理。

能力欄位 `package_hosts` 是最多 32 個互異的 `host_type`；`ready_packages` 最多 256 筆，格式 `{project_id,ref,host_type,package_sha256}`。完整能力物件取代舊值，省略 B4 陣列代表空陣列。`ready_packages` 只允許節點核發的 Project、已發布的可見套件、已宣告的宿主類型與完全相符的摘要。重複 `(project_id,ref)`、未宣告的宿主類型或摘要不符回 `400 invalid_request`，超出核發範圍回 `404 not_found`。同 Project 內的 Workspace 授權在派工和取用時再查。就緒狀態由部署者核准安裝後由節點回報；新安裝未就緒時維持排隊。

套件領件另附 MCP 的 `assignment.package_entrypoints`。每筆依 manifest 順序包含 `ref`、`host_type`、`package_sha256` 及部署者預先安裝的本機絕對路徑 `entrypoint_path`。轉接器驗證預先安裝的檔案與租約範圍內下載的附件；宿主依部署者核准的方式載入。設定格式見[操作指南](../docs/guides/agent-resources.md#套件型-skill)。

## B5 批次升級、撤銷與保留

`POST R/upgrades/preview` 接收 `{from_revision,to_revision,targets:[{target,expected_revision}]}`。兩個資源版號必須不同；目標 1–50 筆且不可重複。每項在每個設定欄位將舊固定引用換為新固定引用，預覽 `changes:[{field,before,after}]` 及 `blockers`。Gateway 依目標驗證授權、基準 revision、引用類型、有效政策與委派、封存／撤銷及相依性。`from_revision` 可是被撤銷版，`to_revision` 必須可新增引用。驗證失敗的個別目標保留結果，越界或查無一律回該項的 `not_found`。

回應 `200 {preview_id,expires_at,results:[AgentResourceUpgradeResult]}`。預覽 ID 綁定呼叫者、資源及完整已驗證請求，期限 15 分鐘。`AgentResourceUpgradeResult` 為 `{target,expected_revision,status,changes,blockers,draft_id?,draft_version?}`，狀態為 `ready`、`blocked` 或 `draft_created`。依請求的目標順序回傳。`changes` 每筆 `field` 為完整 JSON Pointer，`before` 與 `after` 為固定引用。

`POST R/upgrades/apply` 接收 `{preview_id,idempotency_key}`，回 `200 {results:[AgentResourceUpgradeResult]}`。僅對當時 `ready` 的目標，以共同發布流程各自重驗並建立 ReleaseDraft，使用目標 `expected_revision` 作為 `base_revision`，`change_reason_code` 為 `agent_resource_upgrade`。目標獨立交易，成功附原草稿 ID 與版號。未建立的項目回可見的 `blockers`。相同鍵相同內容可重取已接受的逐目標收據，即使原預覽之後過期。失敗目標可重新預覽其當前 revision 再重試。首次套用若預覽已過期回 `409 invalid_state`。正式切換、覆核及回復均依各目標的配置發布流程。

批次預覽、套用與收據重送均先按目標 grant 投影。失去某個目標的讀取權時，該項只回送原請求的目標、其基準版、`blocked`、空 `changes` 及 `not_found`，保留其他可見結果。

資源撤銷在同一交易保存版號狀態與稽核紀錄。佇列顯示 `resource_revoked`，禁止新送件、重試及領件。執行中沿用精簡取消信封，`reason_code` 為 `resource_revoked`。任務的原快照保留來源與當時摘要。正文與資產依保留政策清理前，需確認沒有有效引用、仍須重現的任務快照及未到期的稽核保留需求。清理保存資源、版本、下發及載入中繼資料，且不回收 ID 或 revision。版號詳情已清理時回 `content_purged:true`，省略 `settings`，附件回 `404 not_found`。若冪等重送的原收據包含已清理的內容，回 `409 invalid_state`，該鍵仍占用。

平台管理者可在 `POST /v1/admin/retention/purge` 提供 `agent_resource_before`，作用域為平台或完整 Project。清理後，版本詳情帶 `body_purged_at`，保留名稱、正文大小與摘要。成功操作的冪等回執在內容清理後保留所需的中繼資料。

## 契約範例

- 舊公司 Agent、繼承與明確零項分配、任務快照、註冊、領件及 MCP 報到。[舊格式](fixtures/agent-resources-v1/legacy.json)
- 資源建立、草稿競爭、具名覆核、發布及跨範圍拒絕。[資源庫](fixtures/agent-resources-v1/library.json)
- 預覽、HTTP 與 MCP 的相同 manifest 摘要、載入收據及過期租約。[派工](fixtures/agent-resources-v1/dispatch.json)
- 套件 manifest、附件上傳、就緒、租約下載與摘要錯誤。[套件](fixtures/agent-resources-v1/package.json)
- UTF-8 單筆與解析後文字、單一附件、套件與派工附件的邊界及超出一個位元組。[位元組界限](fixtures/agent-resources-v1/limits.json)
