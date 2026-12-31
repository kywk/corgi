package explain

import "maps"

// Code identifies one reason. Published codes keep their meaning, see
// docs/adr/0021-freeze-v1-contract-at-rc1.md.
type Code string

const (
	CannotDisableSelf       Code = "cannot_disable_self"
	DirectoryNotConfigured  Code = "directory_not_configured"
	AccountIdentifierTaken  Code = "account_identifier_taken"
	AdminAccountNotFound    Code = "admin_account_not_found"
	CannotChangeOwnRole     Code = "cannot_change_own_role"
	SuperadminOnly          Code = "superadmin_only"
	ProjectOutsideWorkspace Code = "project_outside_workspace"
	LastSuperadmin          Code = "last_superadmin"
	SuperadminExists        Code = "superadmin_exists"

	MountLimitExceeded    Code = "mount_limit_exceeded"
	MountDuplicated       Code = "mount_duplicated"
	MountTooLarge         Code = "mount_too_large"
	MountVersionNotFound  Code = "mount_version_not_found"
	MountVersionRevoked   Code = "mount_version_revoked"
	MountResourceArchived Code = "mount_resource_archived"
	MountUnsupported      Code = "mount_unsupported"

	InvalidJSON         Code = "invalid_json"
	BodyMalformed       Code = "body_malformed"
	FieldsMissing       Code = "fields_missing"
	NestedFieldsMissing Code = "nested_fields_missing"
	FieldsUnknown       Code = "fields_unknown"
	NestedFieldsUnknown Code = "nested_fields_unknown"
	FieldInvalid        Code = "field_invalid"

	LoginRejected Code = "login_rejected"
	LoginBlocked  Code = "login_blocked"
)

// messages is the only source of the texts. The contract publishes them as
// x-messages of ProblemDetail, where the console checks its translations.
var messages = map[Code]string{
	CannotDisableSelf:       "不能停用自己的帳號。",
	DirectoryNotConfigured:  "這個環境沒有設定公司目錄，不能指定 directorySubject。",
	AccountIdentifierTaken:  "帳號 ID、登入名稱或公司目錄的 DN 已被使用。",
	AdminAccountNotFound:    "沒有這個管理者帳號，請先由 superadmin 建立。",
	CannotChangeOwnRole:     "不能調整自己的角色，請其他管理者處理。",
	SuperadminOnly:          "只有 superadmin 能授予或變更 superadmin。",
	ProjectOutsideWorkspace: "專案角色中有不屬於這個工作區的專案。",
	LastSuperadmin:          "至少要保留一位可登入的 superadmin。",
	SuperadminExists:        "已有可登入的 superadmin，請由對方在管理台新增管理者。",

	MountLimitExceeded:    "每個 Agent 最多掛載 {max} 項資源。",
	MountDuplicated:       "同一資源只能掛載一個版本。",
	MountTooLarge:         "掛載的全文合計 {total} bytes，超過上限 {max} bytes。",
	MountVersionNotFound:  "這個專案沒有已發布的資源 {resourceId} 第 {revision} 版。",
	MountVersionRevoked:   "「{name}」第 {revision} 版已撤銷，請改掛其他版本。",
	MountResourceArchived: "「{name}」已封存，不能新增掛載。",
	MountUnsupported:      "這個直連 Agent 的 Agent Card 沒有宣告支援 {extension}，送出的 Skill 與 Harness 會被忽略，因此不能掛載。請由 Agent 宣告支援後，以 cardUrl 重新讀取 Card。",

	InvalidJSON:         "請求內容不是有效的 JSON。",
	BodyMalformed:       "請求內容不符合 API 規格：格式不正確。",
	FieldsMissing:       "請求內容不符合 API 規格：缺少 {fields}。",
	NestedFieldsMissing: "請求內容不符合 API 規格：缺少 {parent} 的 {fields}。",
	FieldsUnknown:       "請求內容不符合 API 規格：不接受 {fields}。",
	NestedFieldsUnknown: "請求內容不符合 API 規格：不接受 {parent} 的 {fields}。",
	FieldInvalid:        "請求內容不符合 API 規格：{field} 的值不正確。",

	LoginRejected: "帳號、密碼或管理權杖不正確。",
	LoginBlocked:  "登入失敗次數過多，請稍後再試。",
}

// Messages returns the text template of every code.
func Messages() map[Code]string { return maps.Clone(messages) }
