# Workspace API Key 格式驗證

正式與測試環境的前綴分別為 `corgi_live_` 與 `corgi_test_`。掃描工具先以契約正規表示式擷取完整候選字串，再用 `valid_v2()` 驗證 CRC-32/IEEE。掃描較長的文字時，先依掃描器規則界定候選字串的邊界。通過檢查碼表示候選字串符合 v2 格式。Key 的有效期限、授權和撤銷狀態由 Gateway 驗證。

以下指令從儲存庫根目錄執行，取出共用的 body 與 CRC 合成向量，分別搭配兩種前綴，並驗證原檢查碼以及缺少或修改檢查碼的反例。程式使用 Python 3.9 以上的標準函式庫，輸出只有驗證結果。

```sh
python3 -B -m unittest discover -s examples/key-scanner -v
python3 examples/key-scanner/verify.py --fixture contracts/fixtures/consumer-governance/key-format.json
```

掃描器也可以把單一候選字串透過標準輸入交給 `verify.py`，以結束碼 `0` 判斷格式有效，以 `1` 判斷格式無效。 [合成向量](../../contracts/fixtures/consumer-governance/key-format.json)
