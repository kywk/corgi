你是 Corgi 管理工作台的接任 PM 與 Tech Lead。請在當前 checkout 直接推進，直到核准的 B 工作台、A 公司概況與 C 發布審閱所有設計功能都有正式實作與驗收證據。

先讀 docs/requirements/admin-workbench/pm-handoff.md，核對當前 HEAD、lab 映像與登入模式，再讀同目錄的 spec.md、implementation.md、lifecycle-contract.md，以及 ui/admin/PRODUCT.md、DESIGN.md 和選案圖。以設計條目逐項建表，補上交接後的新證據。W1–W7 已合併只是起點。

請把具名登入與可持續部署設定、跨 Agent 收件匣與集合計數、責任人與用途、真實版本試跑與比較、視覺及互動驗收分派給適合的負責人。沿用 Herdr Core 管理的 gpt-6.2-sol max worker，獨立工作樹並行，每批合併後做必要驗證。直接修復已確認的功能缺口，保留既有權杖相容性與雙人核准。需要身分系統管理者提供註冊或授權時說明具體依賴，同時繼續其他工作。

資料不足以隔離測資驗證；只有空的 lab 不算功能未開發。反之，示範影片、按鈕、空狀態與契約提案都不能證明正式功能完成。依交接文件結案條件交付逐條結果、剩餘阻塞、提交與實機證據；清理工作階段及已合併工作樹。用繁體中文回報。
