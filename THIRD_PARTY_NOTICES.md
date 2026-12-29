# 来源与许可

自有 Go 实现、模拟器、验证脚本及说明采用 MIT；第三方依赖保留其原有许可。本项目没有打包海康 Java/C++ 安全认证库、设备 SDK、受限手册、受限图片或其他 ThingsPanel 企业插件代码。

| 依赖 | 固定版本 | 许可及随附资料 |
| --- | --- | --- |
| ThingsPanel device-connector-sdk-go | v1.1.0 / fa39f24ea7bdcbe781029ec515713e7804250134 | Apache-2.0；licenses 下包含官方 LICENSE 与 LICENSE_SCOPE.md |
| Eclipse Paho MQTT Go | v1.5.0 | EPL-2.0 / EDL-1.0，随附 LICENSE 和 NOTICE |
| Gorilla WebSocket | v1.5.3 | BSD-2-Clause，随附 LICENSE |
| golang.org/x/net | v0.27.0 | BSD-3-Clause，随附 LICENSE |
| golang.org/x/sync | v0.7.0 | BSD-3-Clause，随附 LICENSE |

SDK v1.1.0 原归档未附许可证文件；官方在提交 `b9d144ebf337200717dd606f10512f69ebc5607b` 的 LICENSE_SCOPE.md 中明确把授权扩展到这一固定提交。这里保留补充授权文件，不改旧版本、模块或校验和。

[官方 SDK 授权范围](https://github.com/ThingsPanel/device-connector-sdk-go/blob/b9d144ebf337200717dd606f10512f69ebc5607b/LICENSE_SCOPE.md)。Go 运行库和最终容器基础系统的软件包仍适用各自许可证；分发前需保存构建时的依赖清单与镜像软件清单。

## 同类开源证据

- [kigangka/hik-api-server](https://github.com/kigangka/hik-api-server/tree/1a910c851ce6a06f51f550657a2f165ef413ed77)：MIT，存在 iSecure Center API 服务的同类开源实现。
- [Accurio/Hikvision-OpenAPI-Signer](https://github.com/Accurio/Hikvision-OpenAPI-Signer/tree/14be9d553dce9f8661a421c6e8acebc4f23f324f)：Apache-2.0，存在 Artemis 签名器的同类开源实现。

以上仅作为同类开源与许可判断依据，没有复制或引入其实现。API 字段和请求依据海康公开官方文档独立实现。Kit 没有可确认的仓库许可证，本项目保留 SDK 版本及对外契约，最终业务源文件均独立编写，没有再分发 Kit 模板源文件。旧 ThingsPanel iSecureCenter 企业插件不在本项目授权或复用范围内。

其他公开参考与具体边界见 [community-evidence.md](docs/community-evidence.md)。没有引入参考项目代码，亦没有把未明确许可的 SDK 转写项目打包。
