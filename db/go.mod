module github.com/keron-8620/go-pkg/db

go 1.27.4

require (
	github.com/keron-8620/go-pkg/errorx v0.4.0
	github.com/stretchr/testify v1.12.1
)

require go.yaml.in/yaml/v3 v3.0.5 // indirect

// errorx 尚未发布 v0.4.0；本仓库开发时指向本地模块，发布前移除本行并推送 tag。
replace github.com/keron-8620/go-pkg/errorx => ../errorx
