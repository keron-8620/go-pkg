module github.com/keron-8620/go-pkg/remote

go 1.27.4

require (
	github.com/keron-8620/go-pkg/errorx v0.4.0
	github.com/keron-8620/go-pkg/fileutils v0.1.0
	github.com/masterzen/winrm v0.0.0-20261203182748-da935e8e1142
	github.com/stretchr/testify v1.12.1
	golang.org/x/crypto v0.60.0
)

// errorx v0.4.0、fileutils v0.1.0 已发布；本仓库开发时指向本地模块。
// 发布 remote 前移除以下 replace 行并重新运行 go mod tidy。
replace github.com/keron-8620/go-pkg/errorx => ../errorx

replace github.com/keron-8620/go-pkg/fileutils => ../fileutils

require (
	github.com/Azure/go-ntlmssp v0.1.2-0.20261111092545-5846b35b583b // indirect
	github.com/ChrisTrenkamp/goxpath v0.0.0-20210404020558-97928f7e12b6 // indirect
	github.com/gofrs/uuid v4.4.0+incompatible // indirect
	github.com/hashicorp/go-uuid v1.0.3 // indirect
	github.com/jcmturner/aescts/v2 v2.0.0 // indirect
	github.com/jcmturner/dnsutils/v2 v2.0.0 // indirect
	github.com/jcmturner/gofork v1.7.6 // indirect
	github.com/jcmturner/goidentity/v6 v6.0.1 // indirect
	github.com/jcmturner/gokrb5/v8 v8.4.4 // indirect
	github.com/jcmturner/rpc/v2 v2.0.3 // indirect
	github.com/masterzen/simplexml v0.0.0-20190410153822-31eea3082786 // indirect
	go.yaml.in/yaml/v3 v3.0.5 // indirect
	golang.org/x/net v0.63.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
	golang.org/x/text v0.44.0 // indirect
)
