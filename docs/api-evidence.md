# iSecure Center 官方接口证据

核查时间：2026-12-29 UTC。只引用海康公开的 iSecure Center 文档；HikCentral Professional、萤石云和单机 SDK 的相似接口不作为本实现的兼容证据。没有目标现场资料，因此官方“适配版本”不等于已对所有版本验收。

| 实现能力 | 官方路径 | 证据与限制 |
| --- | --- | --- |
| HTTPS 与授权 | `/artemis/{uri}` | [官方接口规则](https://open.hikvision.com/docs/d633d8d3f73b4b7b964456568f51b3c2)：POST JSON、AK/SK，每个 API 单独授权 |
| 摘要认证 | X-Ca-Key / X-Ca-Signature / X-Ca-Signature-Headers | [官方调用认证](https://open.hikvision.com/docs/c5ec27907da74982b9c2e3a4e8abee27)：HMAC-SHA256、Base64、Header 规范顺序及缺失标准 Header 的换行规则；测试使用官方已公开示例向量 |
| 组织列表 | `/artemis/api/resource/v1/org/orgList` | [官方组织管理与查询](https://open.hikvision.com/docs/cfee5b180a4045348d70e463f6da0ef4)：v1 组织列表、分页、父组织关系；不把区域字段改解释为组织 |
| 摄像头通道 | `/artemis/api/resource/v1/cameras` | [官方视频资源](https://open.hikvision.com/docs/docId?productId=5c67f1e2f05948198c909700&tagPath=API%E5%88%97%E8%A1%A8-%E8%A7%86%E9%A2%91%E5%BA%94%E7%94%A8%E6%9C%8D%E5%8A%A1-%E8%A7%86%E9%A2%91%E8%B5%84%E6%BA%90&version=%2Ff95e951cefc54578b523d1738f65f0a1)：cameraIndexCode、cameraName、regionIndexCode、encodeDevIndexCode；请求 pageNo/pageSize。超范围可能重复最后一页，连接器按 total 抑制 |
| 摄像头在线 | 默认关闭的 community-nms-v1 实验接口 | 上述 v1 cameras 的 status 被官方注明为暂不使用扩展字段；专用 `/api/nms/v1/online/camera/get` 只检索到非官方二手材料，已依据用户授权隔离为实验配置；出处与字段不确定性见 community-evidence.md |
| 预览 URL | `/artemis/api/video/v2/cameras/previewURLs` | [官方视频能力](https://open.hikvision.com/docs/docId?productId=5c67f1e2f05948198c909700&tagPath=API%E5%88%97%E8%A1%A8-%E8%A7%86%E9%A2%91%E5%BA%94%E7%94%A8%E6%9C%8D%E5%8A%A1-%E8%A7%86%E9%A2%91%E8%83%BD%E5%8A%9B&version=%2Ff95e951cefc54578b523d1738f65f0a1)：iSecure V1.4+，需 mgc；cameraIndexCode、protocol、streamType、transmode；地址有效期 5 分钟，按需获取 |
| 事件订阅 | `/artemis/api/eventService/v1/eventSubscriptionByEventTypes` | [官方事件服务](https://open.hikvision.com/docs/docId?productId=5c67f1e2f05948198c909700&tagPath=API%E5%88%97%E8%A1%A8-%E4%BA%8B%E4%BB%B6%E6%9C%8D%E5%8A%A1&version=%2Ff95e951cefc54578b523d1738f65f0a1)：事件码数组、eventDest、subType=0，回调及时返回 HTTP 200。接收接口不需要厂商认证，所以本插件要求隔离反向代理、来源白名单和独立随机路径 |
| 回调公共字段 | OnEventNotify / params.events | [官方事件报文公共字段实例](https://open.hikvision.com/docs/docId?productId=5c67f1e2f05948198c909700&tagPath=%E9%99%84%E5%BD%95-%E9%99%84%E5%BD%95D+%E4%BA%8B%E4%BB%B6%E5%88%97%E8%A1%A8-%E9%99%84%E5%BD%95D3+%E8%BD%A6%E8%BE%86%E7%AE%A1%E7%90%86%E4%BA%8B%E4%BB%B6-%E9%99%84%E5%BD%95D3.1+%E5%81%9C%E8%BD%A6%E5%9C%BA%E4%BA%8B%E4%BB%B6&version=%2Ff95e951cefc54578b523d1738f65f0a1)：只用 envelope、eventId/eventType/srcIndex/srcType/status/happenTime。示例来自其他业务的公共字段结构，不作为任何视频告警类型或私有 data 的证据；真实视频告警样本仍待确认 |

仅独立实现上述公共逻辑。没有加入 PTZ、回放、门禁控制、截图下载或视频存储。mock 中的事件码只是离线 fixture，不证明目标现场已授权或产生该类视频告警。上游错误的 msg 和原始 HTTP 响应不写入日志，避免厂商回显密钥或受限地址。

## 本机与市场核重

本机 ThingsPanel 官网资料保留过 iSecureCenter 企业版接入说明，但不公开源码；未访问或复制企业实现。2026-12-29 的 GitHub ThingsPanel 全组织分页名称核重无 hikvision/isecure 匹配；正式资源中心公开插件列表 66 条无匹配。公开列表不包含所有待审或私有条目，未来正式投稿前仍应按同 ID 和版本查询账号回执，不据此保证不存在待审重名。
