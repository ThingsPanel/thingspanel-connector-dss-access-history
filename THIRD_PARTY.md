# 来源和许可

自研 Go/Python 实现为 MIT，未复制社区客户端代码。协议事实参考：
https://github.com/mwandotheboss/Dahua-DSS-Integration/tree/be43e50654dcd9e86c84704c93d9ceda66539155
其根 LICENSE 为 MIT，2024 Zephania Mwando；该事实不授予大华软件、文档或 API 使用权。

Go SDK v1.1.0 对应 fa39f24ea7bdcbe781029ec515713e7804250134；官方 b9d144ebf337200717dd606f10512f69ebc5607b LICENSE_SCOPE 补授权 Apache-2.0。旧 module archive 无 LICENSE，随附 licenses/sdk-LICENSE 与 sdk-LICENSE_SCOPE.md。未重授权 SDK。

依赖 Paho v1.5.0（EPL-2.0 OR BSD-3-Clause）、Gorilla WebSocket v1.5.3（BSD-2-Clause）、x/net v0.27.0 与 x/sync v0.7.0（BSD-3-Clause）。原许可证、Paho NOTICE 保存在 licenses/，分发时保留。许可证副本读取自本机现有已归档原文，未修改。新的MIT仅适用于独立新增代码。

本地 e2e 调用已安装的 Go、OpenSSL、Mosquitto CLI，不打包这些工具。无厂商二进制、商业SDK或受限样例。未做漏洞数据库审计、正式构建镜像或再分发。
