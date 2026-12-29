# 公开实现与实验接口依据

本实现独立编写；以下项目用于接口交叉核对，没有复制其源代码或引入厂商 SDK。未有现场授权或真实厂商测试，不把社区实现推断为官方认证。

| 来源 | 固定提交 / 许可证 | 核对范围与不确定性 |
| --- | --- | --- |
| [kigangka/hik-api-server](https://github.com/kigangka/hik-api-server/tree/1a910c851ce6a06f51f550657a2f165ef413ed77) | 1a910c851ce6a06f51f550657a2f165ef413ed77 / MIT | iSecure 服务接入、预览 v2、事件订阅和查询。没有据此宣称支持所有产品版本 |
| [jiechengyang/i-secure-center](https://github.com/jiechengyang/i-secure-center/tree/76e64131b04ed38de655926a25acba4a1c661ccd) | 76e64131b04ed38de655926a25acba4a1c661ccd / Apache-2.0 | PHP/Yii2 组件，摄像头分页 v1、组织化 API、预览参数及合作方权限边界。版本较早，不能代替 v2 或在线接口证据 |
| [Accurio/Hikvision-OpenAPI-Signer](https://github.com/Accurio/Hikvision-OpenAPI-Signer/tree/14be9d553dce9f8661a421c6e8acebc4f23f324f) | 14be9d553dce9f8661a421c6e8acebc4f23f324f / Apache-2.0 | Artemis 请求签名。实现以官方签名文档及公开示例向量为准 |
| [rxda/go-hikvision-artemis-sdk](https://github.com/rxda/go-hikvision-artemis-sdk/tree/a53a536fa6e60dcf85a8b7351ebe45a41750b264) | a53a536fa6e60dcf85a8b7351ebe45a41750b264 / MIT | Go Artemis 请求封装的同类实现。没有将其当作摄像头在线返回结构的证据 |

`litesz/Xc.HiKVisionSdk` 和 Java 转写版检索时没有明确可核实的仓库许可证，不复制、不打包其源码。空仓库不算接口证据。

## 实验在线查询

默认 `online_profile=disabled`，在线状态为 `unknown`。显式选择 `community-nms-v1` 后才请求：

- POST `/artemis/api/nms/v1/online/camera/get`
- 请求：`indexCodes` 为绑定监控点标识数组，`pageNo=1`、`pageSize` 为批次长度（插件自行限制最多 1000）。
- 响应：`data.list[].indexCode` 对应通道；`online` 的字符串/数字 `1` → online，`0` → offline；其他值、缺失通道和请求失败都维持 unknown。
- 不使用资源列表中被标注“暂不使用”的 `status` 扩展字段，不用 API 可达性代替摄像头在线。

接口路径通过[独立 H5S 集成说明](https://www.linkingvision.cn/download/documentation/h5stream/archive/H5S%E8%A7%86%E9%A2%91%E5%B9%B3%E5%8F%B0%20%E4%B8%AD%E6%96%87%E6%89%8B%E5%86%8C%20r12.pdf)与[公开 Java 对接实例](https://blog.51cto.com/u_14191/7030216)交叉核对；后者给出 indexCodes、indexCode 与 online 的使用，前者另说明巡检计划可能影响结果。这些为二手证据，不是现场官方接口说明；没有再分发文档、代码或图片。

首版模拟采用标注为 V1.5.100 的虚拟接口，不宣称已覆盖真实 V1.5.100 或其他版本。现场需核实 NMS 服务、巡检配置、API 权限、状态时效和返回结构。实验模式不能绕过厂商授权。
