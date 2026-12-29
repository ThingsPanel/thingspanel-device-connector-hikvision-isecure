# ThingsPanel 海康 iSecure Center 接入

模拟验证首版 `0.1.0`，插件 ID `hikvision-isecure`。仅面向 iSecure Center 的 Artemis OpenAPI；已完成独立模拟服务、真实本地 ThingsPanel 绑定/遥测读回和虚拟视频播放验证；尚未完成真实海康上游与正式签名 Agent 安装。首版按模拟验证范围发布，现场适用性需另行验收。

本项目发现摄像头通道、查询组织、按需取得上游预览地址、订阅指定告警并将精简告警指标上报 ThingsPanel。视频直接由上游提供，不转流、不转码、不保存视频，也不接萤石或单机设备 SDK。

## 能力与条件

| 能力 | 行为 | 兼容边界 |
| --- | --- | --- |
| 组织查询 | 保留组织 ID、名称、父节点和路径，分页查询 | iSecure 官方组织列表 v1，不将组织当作摄像头区域 |
| 摄像头通道发现 | 使用 cameraIndexCode 标识，带区域和编码设备 ID | 官方监控点分页 v1；区域 ID 只保留原值，不猜测组织关系 |
| 绑定生命周期 | 启动、平台通知、周期对账；更新凭据、解绑清理 | SDK v1.1.0 托管身份；异常或缺失快照不清空有效绑定 |
| 在线状态 | 默认 unknown；显式实验配置可查 online/offline/unknown | community-nms-v1 依据公开实现与独立资料交叉核对，仅完成模拟验证；资源列表 status 不用于在线判断 |
| API 可达性 | 每 30 秒上报 upstream_reachable 和 observed_at | 不代表摄像头在线、流可播放或视频质量 |
| 按需预览 | 每次调用 v2 取新地址，不抓取媒体、不缓存、不写入遥测或队列 | 官方要求 iSecure V1.4+、mgc 服务和接口授权；返回地址的官方有效期为 5 分钟，网络与播放工具还须现场验证 |
| 告警 | 显式事件码白名单，独立接收路径，持久队列后返回 200 | 仅处理 srcType=camera 且匹配当前绑定的事件；实际视频告警码和样本待现场确认 |

## 配置与部署

1. 现场确认 **实际 iSecure 产品及补丁版本**，开放 API 网关，给每个租户接入点分配独立 AppKey/AppSecret。逐项授权组织列表、摄像头列表、预览 v2，以及需要时的订阅和订阅查询接口。AppKey 的 API 权限和资源范围由现场海康管理人员核实。
2. 在 ThingsPanel 安装后创建租户接入点，填写 HTTPS 原站地址 `base_url`、`isecure_version`、`app_key`、`app_secret`。地址不要带 `/artemis`、路径、账号或查询参数。正式证书需被系统信任；内部 CA 由运维通过 `ISCE_CA_FILE` 只读挂载。没有跳过证书校验开关。
3. 发现并绑定摄像头，设备配置只包含监控点、区域和编码设备标识。厂商密钥留在接入点，MQTT 用平台分配的设备凭据，管理 API 用平台注入的运行身份。
4. 需要告警时，按现场官方事件表填写英文逗号分隔的 `event_types`，生成 32~64 位随机十六进制 `event_receiver_key`，并填写 `event_receiver_origin` HTTPS 反向代理原站。上游回调为 `/isecure/events/<key>`。反向代理只暴露此路径，限制海康上游来源 IP，不记录路径密钥或请求载荷。SDK 的管理、发现和命令路由仅对可信 ThingsPanel 后端可达。
5. 持久卷挂到 `/data`，单实例、单写入者，UID/GID 10001 可写。私有 CA 只读挂载；镜像支持非 root、只读根文件系统与删除所有 Linux capabilities。正式 Agent 必须支持该持久卷和网络布局，经目录维护方验证后才能安装。

运行环境变量：

```text
CONNECTOR_SERVICE_IDENTIFIER=hikvision-isecure
CONNECTOR_INSTANCE_ID=<由平台分配>
THINGSPANEL_BACKEND_URL=<由平台注入>
TP_PLUGIN_RUNTIME_TOKEN_FILE=<只读托管身份文件>
TP_MQTT_BROKER=<由平台注入>
CONNECTOR_LISTEN_ADDR=:9001
ISCE_STATE_DIR=/data
ISCE_CA_FILE=<可选内部 CA 文件>
SERVICE_SYNC_INTERVAL=60s
```

健康检查 `/health` 只说明进程存活，不是上游、安装授权或摄像头就绪证明。运行身份永久失效时停止对账并撤销本地绑定。不要把租户提供的第三方凭据用于平台 API。

## 请求与指标

后端对 `/api/v1/device/command` 发送 SDK 命令：

```json
{"device_id":"<已绑定设备ID>","command":{"method":"preview","params":{"protocol":"rtsp","stream_type":0}}}
```

预览支持 `rtsp`、`rtmp`、`hls`、`ws`，流类型 0/1/2。`query` 且 `params="stream_url"` 是相同按需查询的兼容入口。SDK 响应使用 `ok` 与 JSON 字符串 `message`；地址只返回当前请求方，平台播放器对接尚未验证。组织查询命令为 `organizations`，参数 `page` 和 `page_size`；在线查询 `online_status` 明确返回未知及原因。其他控制命令不开放。

设备 MQTT topic 为 `devices/telemetry`，QoS 1。可达性字段为 `upstream_reachable`、`camera_online_state="unknown"`、`observed_at`。告警字段为 `alarm_event_id`、`alarm_event_type`、`alarm_status`、`alarm_happen_time`、`observed_at`。当前是精简遥测映射，不宣称已接入 ThingsPanel 原生设备事件历史、告警规则或场景联动。显式实验在线模式会上报 camera_online_source；不认识的状态或接口错误保持 unknown。平台连接在线状态仍须遵循目标 broker 的身份和状态策略。

## 告警可靠性

每个回调先校验大小、结构、事件码及当前绑定，再将精简元数据和待发送列表原子写入 `/data/events.json`，同步落盘成功才返回 HTTP 200。载荷超过 1 MiB 返回 413，结构错误返回 400，磁盘不可写或容量耗尽返回 503，以便上游重试。只存事件元数据，不存事件原始详情、图片、视频或凭据。

去重键包含接入点范围、事件 ID、源通道、类型、状态和发生时间，因此重复投递被抑制，开始/停止仍分别上报。完成记录保留 24 小时，最多 10000 条；未成功发送的记录不被时间清理。MQTT 不可用时不占用持久队列锁，接收仍能落盘。每轮最多尝试 64 个待发送项。重启后先等待有效绑定对账，再恢复积压发送；解绑或绑定到其他通道时舍弃旧待发目标。

MQTT 确认与磁盘完成标记之间发生进程崩溃，仍可能重复上报。保证为至少一次尝试，不能宣称跨进程崩溃的严格恰好一次。队列空间满时需要恢复 broker 或人工处理专属状态卷，不能直接删文件重置去重。

订阅只在显式配置后创建，并通过官方订阅查询读回接收地址和全部事件码；读回不一致或未授权均不记为订阅成功。失败按对账周期重试，重启重新应用。解绑设备不调用全局退订：海康退订接口按合作方事件类型生效，会影响其他接收者。删除接入点或更换事件码后，应由现场管理员用该接入点专用 AppKey 检查并清理旧订阅。不要与其他应用共用 AppKey；当前不支持同一网关 AppKey 同时用于多个告警接入点。

## 验证

```sh
go test -race ./...
go vet ./...
python3 tools/native_e2e.py
```

端到端脚本需要本机 Go、OpenSSL、mosquitto、mosquitto_sub，使用动态空闲端口、临时 CA、本地 API fixture、真实独立 MQTT broker，仅清理本次创建的进程。证据写入 `docs/acceptance-native.json`。模拟通过不代表海康认证或正式平台安装通过。

```sh
docker build -t thingspanel-hikvision-isecure:candidate .
```

首版镜像在构建成功、非 root/只读容器验证、目标架构及摘要确定，并完成模拟与真实平台读回后发布。正式签名 Agent 目录暂未纳入；本次核对的本地 v1.4.10 Agent 配置拒绝持久卷，需维护方扩展受控持久化配置后才能一键安装。现阶段容器部署需显式挂载 /data 并登记服务。`plugin-catalog-entry.example.json` 的 `image_id=null` 是明确的未就绪标记，不能签名分发。独立测试不得覆盖共享目录、密钥或生产平台。

详见 [官方接口证据](docs/api-evidence.md)、[验收状态](docs/acceptance.md)、[发布前检查](docs/release-gates.md) 和 [来源与依赖许可](THIRD_PARTY_NOTICES.md)。自有实现采用 MIT，依赖许可保留。首版发布依据用户确认的模拟验证范围；真实上游与正式签名安装单独补验，不冒充已通过。

容器环境恢复后可运行 `python3 tools/container_smoke.py`，它使用独立容器名和状态卷，验证非 root、只读根文件系统、健康和卷重启保留；只清理本次创建的资源。`python3 tools/release_check.py` 查看当前发布缺项，不会调用资源中心。当前预期退出码为 1，表示维持候选状态。

## 实验在线与命令主题

`online_profile=community-nms-v1` 才启用社区 NMS 实验接口；默认 disabled。参见 [公开实现及不确定性](docs/community-evidence.md)。设备凭据连接 MQTT 后只订阅本设备编号的 `devices/command/<number>/+` 与 `plugin/hikvision-isecure/devices/command/<number>/+`，回执发 `devices/command/response/<request_id>`。保留 SDK HTTP 命令入口。请求方需要使用新请求 ID 重新取得过期预览地址；插件不接管播放器。地址不进入插件普通日志、遥测或事件队列；平台命令回执可按目标平台策略保存查询结果。

低资源验证可设置 `ISCE_POLL_INTERVAL=5s`（默认 30s，最小 5s）。依赖下载不通时，使用 `tools/build_release_image.py` 从干净提交在宿主机交叉编译，再构建无依赖下载的运行镜像；需要一个已可信构建、包含系统 CA 的本地镜像作为 `--ca-from-image` 来源。正式构建记录源码提交、二进制摘要与 CA 来源。

## 发行制品

公开镜像（amd64 / arm64）：

```text
ghcr.io/thingspanel/thingspanel-device-connector-hikvision-isecure@sha256:7cf148dd96205687fa4248a611ee560f8ca192c34f0105de055b00ed9dadce53
```

[发行构建与固定摘要容器验证](https://github.com/ThingsPanel/thingspanel-device-connector-hikvision-isecure/actions/runs/52419865697)。匿名镜像清单读取和摘要计算已核对两种架构。源码构建提交为 `1ba973840379279747c3f5c542710d89d58b560e`。资源中心已接收 0.1.0，当前为待审核；不代表真机或签名安装通过。投稿清单与回执见 docs/resource-center-manifest.json 和 docs/resource-center-receipt.json。
