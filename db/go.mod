module github.com/keron-8620/go-pkg/db

go 1.27.4

require (
	github.com/jmoiron/sqlx v1.4.0
	github.com/keron-8620/go-pkg/errorx v0.5.0
	github.com/stretchr/testify v1.12.1
	modernc.org/sqlite v1.64.0
)

// errorx v0.5.0 尚未打 tag 发布，开发期间指向本地模块。
// 发布 db 前先推送 errorx/v0.5.0，再移除以下 replace 并重新运行 go mod tidy。
replace github.com/keron-8620/go-pkg/errorx => ../errorx

require (
	github.com/dustin/go-humanize v1.1.0 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/mattn/go-isatty v0.0.24 // indirect
	github.com/ncruces/go-strftime v1.1.0 // indirect
	github.com/remyoudompheng/bigfft v0.0.0-20230129092748-24d4a6f8daec // indirect
	go.yaml.in/yaml/v3 v3.0.5 // indirect
	golang.org/x/sys v0.49.0 // indirect
	modernc.org/libc v1.80.1 // indirect
	modernc.org/mathutil v1.7.1 // indirect
	modernc.org/memory v1.12.1 // indirect
)
