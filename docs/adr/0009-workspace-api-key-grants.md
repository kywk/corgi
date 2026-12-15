# API Key 歸屬 Workspace，逐一授權 Project

原本每把 Project Key 綁定一個專案，讓同一服務跨專案工作時必須管理多組憑證。改由 Workspace 統一管理 API Key 的生命週期，保留每個 Project 的獨立授權，讓服務共用憑證且維持 Workspace 隔離。這也讓一把 Key 的停用會同時影響所有獲授權的專案，後臺須明列受影響範圍。
