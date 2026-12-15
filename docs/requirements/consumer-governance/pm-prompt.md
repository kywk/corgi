# Key 治理交接

依[需求索引](../README.md)確認範圍，再查[治理規格](spec.md)、[管理介面](interfaces.md)及[驗收案例](acceptance.md)。核對核發、暫停、撤銷、輪替、交接、成本及通知。Workspace API Key 與 OAuth 服務權杖代表服務，宿主須自行驗證登入者與任務的歸屬。需要 Gateway 區分使用者時採 OAuth 委派權杖。

驗證輪替前後任務存取與跨譜系拒絕，另驗 OAuth 委派主體隔離。交付時分列通過、略過與尚待環境驗證。
