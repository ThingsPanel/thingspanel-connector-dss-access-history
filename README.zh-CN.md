# 大华 DSS 门禁历史与按需查询连接器

通过 HTTPS 查询 DSS 门禁历史记录，按已知门点 ID 筛选，并经 ThingsPanel 托管绑定和 MQTT 上报脱敏事件。适用于验证门禁历史数据接入，当前为**社区接口参考的实验版本**，尚未验证真实 DSS build，不代表大华官方认证或全系列兼容。

## 支持范围

| 能力 | 当前支持 | 边界 |
|---|---|---|
| HTTPS 登录 | 两阶段挑战登录，HTTP401最多重新登录并重试一次 | clientType固定WINPC_V2；会话上限、登出和续期需按实际版本确认 |
| 历史记录 | 指定起始时间，分页查询后按channelId筛选；可选MQTT按需查询 | pageData/id/alarmTime/channelId及Unix秒语义来自社区实现 |
| 配置发现 | 返回用户填写的单个门点配置 | 不调用厂商资源目录，不证明该门点存在 |
| 补采与去重 | 固定窗口、重叠查询、持久水位、HMAC事件键 | 有限补查窗口；不是跨MQTT和文件的事务 |
| ThingsPanel接入 | SDK v1.1.0表单、托管绑定回读、设备凭据MQTT QoS1上报 | 正式平台安装、Agent持久卷与厂商许可需单独核验 |
| 控制与其他业务 | 不提供 | 无开门、权限下发、实时事件订阅、当前门状态、通行结果枚举、视频或停车功能 |

一个接入点配置一个门点；多个门点会分别查询全局历史。不能将本连接器用于通行控制或把历史事件当作当前门状态。

## 安装与运行

需要 Go 1.22+，或自行使用 Dockerfile 构建镜像：

```sh
go build -o dss-access-history .
# 可选本地打包，镜像名称为自定义本地标签
docker build -t local/dss-access-history:1.1.1 .
```

`device-connector.yaml` 为安装草案，HTTP端口9001、健康检查`/health`、connectorKey为`dss-access-history`。1.1.1清单为无可写卷Agent显式选择:memory:（重启可重发），Dockerfile默认目录模式用于有专属卷的手动部署。清单当前使用本地打包标签，不能当作正式拉取地址或发布回执；打包方应填入实际仓库地址与镜像digest，并核对签名安装条目。本次源码返工没有执行镜像发布，也没有可引用的registry发布/拉取回执；不据此断言其他发布流程是否已发布。部署方选择专属持久卷，或在无可写卷的环境显式设置 `DSS_STATE_DIR=:memory:`，并单独注入托管运行身份、MQTT地址及隐私密钥。容器运行用户为UID10001，状态目录应由该用户拥有，权限0700；推荐只读根文件系统和独立可写状态卷。

| 环境变量 | 用途 |
|---|---|
| CONNECTOR_SERVICE_IDENTIFIER | 必须为dss-access-history |
| CONNECTOR_INSTANCE_ID | 平台实例标识 |
| CONNECTOR_LISTEN_ADDR | SDK HTTP监听地址，例如127.0.0.1:9001；容器按网络配置监听:9001 |
| THINGSPANEL_BACKEND_URL | 托管绑定API地址 |
| TP_PLUGIN_RUNTIME_TOKEN / TP_PLUGIN_RUNTIME_TOKEN_FILE | SDK托管运行身份，使用受控密钥注入 |
| TP_MQTT_BROKER | 平台设备MQTT地址 |
| DSS_STATE_DIR | 独占持久状态目录；显式 `:memory:` 使用进程内易失状态，无文件写入 |
| DSS_PRIVACY_KEY | 至少32字节的随机保密值，保持稳定并安全备份 |
| DSS_CA_FILE | 可选PEM CA文件，追加至系统信任池；无效文件使请求失败 |
| DSS_POLL_INTERVAL | 默认30s，最小1s；实际频率应符合厂商配额 |
| DSS_COMMANDS_ENABLED | 设为true才启动MQTT查询监听；默认关闭 |

健康接口只证明SDK进程存活，不证明上游或采集正常。不要在命令行、日志或公开清单中填写真实密码、运行token或隐私密钥。

## 接入配置与示例

在平台接入点填写以下字符串字段，保存后选择配置发现返回的设备进行绑定：

```json
{
  "base_url": "https://dss.example.com:443",
  "username": "<只读账号>",
  "password": "<通过受控表单填写>",
  "dss_product": "<实际产品全名>",
  "dss_build": "<准确完整build>",
  "api_profile": "community-history-v1",
  "channel_id": "<已确认的门点ID>",
  "start_unix": "<开始补采的正整数Unix秒>"
}
```

base_url只接受HTTPS origin，不接受URL内嵌凭据、路径、查询或片段。dss_product、dss_build用于记录与隔离配置，不表示该版本已经验证。api_profile仅接受community-history-v1；旧配置缺省该字段时仍采用同一实验profile，保证原采集配置兼容。没有已验证的DSS产品/build清单，不能据任意填入的版本文字推断兼容。必须事先确认门禁模块、API许可和只读账号权限，并取得对应版本的响应样本。

只调用登录和`POST /obms/api/v1.1/acs/access/record/fetch/page`。认证和字段依据为[社区实现固定版本](https://github.com/mwandotheboss/Dahua-DSS-Integration/tree/be43e50654dcd9e86c84704c93d9ceda66539155)。[大华官方集成说明](https://www.dahuatech.com/products/software/on-premise-software/ecosystem/integration-with-dss)列有门禁历史能力及API文档/开发授权流程；社区开源许可不替代厂商API或软件授权。

## 上报字段

每个匹配门点的历史记录向`devices/telemetry`发送一条事件：

| 字段 | 类型 | 含义 |
|---|---|---|
| dss_access_event_key | 字符串 | 按实例、平台设备、接入配置和源事件身份生成的HMAC-SHA256键，用于消费者去重 |
| dss_access_at | 整数 | 源alarmTime，实验配置按Unix秒解释 |
| dss_access_profile | 字符串 | 固定community-experimental，表明社区实验接口来源 |

不输出原始事件ID、门ID、姓名、车牌、卡号、照片或媒体URL。事件键不表示通行成功，也不应用于还原人员身份。

## 安全与恢复

开启TLS证书验证，最低TLS1.2，不跟随重定向，不记录原始响应或凭据。平台托管身份用于读取权威绑定，设备凭据只用于设备MQTT；通知正文不授予设备身份。每条上报前重新检查绑定和配置，失败则停止该轮发送；解绑或凭据轮换后不继续沿用旧快照。检查与发送之间仍有短暂竞态，平台应同时撤销旧设备凭据。托管身份被明确拒绝时进程停止。

每次处理最多一小时固定时间窗，滞后当前时间5秒，重叠补查300秒；每页100条，最多1000页，以短页结束。缺失/异常响应、页数超限、MQTT未确认或状态保存失败不推进水位。去重最多100000条，超限拒绝推进。状态文件0600，临时文件同步后原子替换并同步目录。

MQTT确认与文件写入之间存在崩溃窗口，可能重发，消费者应按事件键处理至少一次投递。配置或隐私密钥改变会创建新身份空间并可能重发；旧状态文件保留供受控清理。需要扩大历史回放范围时，使用独立配置并选择明确起始时间，注意对下游重复事件的处理。

### 无可写卷的易失模式

设置 `DSS_STATE_DIR=:memory:` 后不创建或读取状态文件，不需要可写状态目录或IPC。一个采集进程内按平台设备、实例和接入配置分别保存水位与去重状态；成功读取绑定快照后，删除已解绑或已更换配置的状态。上游查询或平台绑定读取失败仍按原规则停止推进。此模式没有跨进程共享，禁止让多个采集实例并发处理相同绑定后期待相互去重。

**进程重启、升级、重新调度或解绑后再绑定会从配置起始时间重新补采，可能大量重发。** 相同实例、配置和隐私密钥下事件键保持可复算，消费者仍需持久去重；这不能保证源端保留期以外的数据可恢复。重启后恢复持久水位需要切回受控持久目录，易失状态不会自动迁移。默认目录模式保持原行为，不因只读根文件系统失败而静默降级。

## 已知限制与排障

- 没有真实快照游标或总页数证据，查询过程中数据变化可能漏采；晚到超过300秒、超出源端保留期或同时间海量记录需要单独验证，不能承诺无丢失。
- 每轮重新登录DSS；真实会话配额、登出和续期未验证。多门配置重复全局查询，按上游容量控制轮询频率。
- 无数据时先核对准确build、只读权限、门ID、时间单位、起始时间及时区，再核对CA、网络、MQTT和状态目录。不要关闭TLS以绕过证书错误。
- `/health`正常但无遥测不表示采集正常。日志出现`history cycle incomplete; cursor retained`时，该轮未完成；日志故意不含上游原文，排查应在受控环境对照脱敏样本。
- 启动失败时检查服务标识、实例、平台/MQTT配置、可写状态目录和至少32字节隐私密钥。重启后重复应先核对密钥/配置是否改变，或是否在发布确认与状态落盘之间中断。

## 运行检查

```sh
go test -race ./...
go vet ./...
```

## 许可证

独立新增代码采用[MIT](LICENSE)，未复制厂商SDK、受限文档或社区JS。SDK v1.1.0保留Apache-2.0补授权，Paho v1.5.0保留EPL-2.0 OR BSD-3-Clause，WebSocket v1.5.3及Go扩展包各保留原声明；详见[第三方来源](THIRD_PARTY.md)与`licenses/`。MIT不覆盖或重授权第三方代码、厂商软件、商标或API使用权。

SDK通知兼容：接收`/api/v1/plugin/notification`与`/api/v1/notify/event`，以及SDK断开通知`/api/v1/device/disconnect`。这些入口只唤醒托管绑定回读，不以通知正文中的token或配置建立绑定；不提供旧版设备新增/删除/配置变更HTTP路由或下行控制。测试覆盖两种通知格式、实际唤醒、合并重复通知、断开请求及非法JSON拒绝。


## MQTT按需历史查询

此功能增加`history.query`命令与查询汇总遥测，保留原定时历史事件上报。设置DSS_COMMANDS_ENABLED=true，并在接入点显式设置allow_history_query=true，才能查询该接入点下已绑定设备。查询桥只使用权威绑定返回的设备凭据，不需要TP_MQTT_USER/TP_MQTT_PASS。每个绑定按真实平台device_number订阅自己的命令主题，保持独立长连接；查询结果及ACK复用该连接，不为每次命令建立短连接。绑定/配置/凭据变化时关闭旧连接，重新授权新连接。平台需允许相应设备订阅及回执ACL。默认不开启命令监听或查询授权；所有门控写入方法始终拒绝，不把查询授权当成开门授权。

发布到`plugin/dss-access-history/devices/command/<平台device_number>/<message_id>`：

```json
{"method":"history.query","params":{"start_unix":1700000000,"end_unix":1700000300}}
```

示例时间需替换成源系统确实保留的范围，起始不得早于接入配置start_unix，跨度最多一小时，结束不得晚于当前时间减5秒。只接受这两个整数参数；拒绝任意URL、门点覆盖和额外字段。不接受retained命令，队列超限或连接失败可能无回执，应按超时失败处理。

每条命令先回读权威绑定与显式权限，再独立查询上游最多100页、每页100条。结果按绑定门点过滤并按源ID去重，不改变定时采集水位；发布前再次确认绑定与凭据未变。结果遥测新增dss_history_query_count（匹配且去重的记录数）与dss_history_query_latest_at（最新源Unix秒，无记录为0），并保留dss_access_profile。原始记录身份与人员数据不进入结果。

结果遥测获MQTT QoS1确认后才向`devices/command/response/<message_id>`发送`{"result":0,"message":"success","ts":...}`；失败result=1。不明响应、页数超限、解绑、权限关闭、凭据变化或遥测未确认都不返回成功。result=0表示授权查询完成和broker已确认汇总，不表示硬件动作、平台入库或真实DSS兼容验证。

每个绑定订阅会话内缓存最多10000个message_id：相同ID和请求重发原回执，不重复查询或发遥测；相同ID不同请求拒绝，容量满拒绝新增。缓存不跨重启、解绑重绑或配置/凭据轮换持久化，因此这些情况下可能重新查询；这里没有可重放的物理写操作。HTTP OnCommand没有开放。

本分支的门禁历史查询限于社区协议配置，产品与版本证据见下文。

命令绑定管理每秒回读一次；解绑或托管读取失败会取消旧订阅，未绑定/外部设备的主题没有监听者，因此通常表现为ACK超时而不是显式失败包。超时不代表成功。正在执行的查询仍会在独立读取前与结果发布前核对权威绑定；权限关闭时返回失败，不查询上游。多实例处理同一设备需要平台另外限制，不支持跨实例共享消息去重。


## 1.1.1 适配证据状态

1.1.1为源码返工和打包目标，不是DSS版本号。当前[证据状态](evidence/status-1.1.1.json)中的已验证产品/build为空：仅有社区实现依据及合成模拟测试，没有能公开引用的对应厂商build接口包或脱敏真实响应。因此本版本仍不可宣称已满足指定DSS版本兼容审核；不能将测试模拟器中的产品/build文字当作厂商证明。

登录成功要求HTTP200和非空token；若含code，则必须为整数1000。历史响应code必须1000、pageData必须存在，每条alarmTime必须能按整数Unix秒落在请求窗口内，否则拒绝推进/成功回执，不自动猜测或换算毫秒。401最多重登一次，持续401或403终止本次操作；这属于失效后重新认证，不是经过厂商确认的主动会话续期。当前未实现未经证实的TTL解释、keepalive或续期端点。分页和门点过滤仍遵循公开社区profile，真实分页完整性、会话时长与时间语义需授权样本核实。

部署和重投前，应取得产品全名/完整build、对应API文档版本或脱敏真实认证与至少两页历史响应，以及真实镜像地址/digest/发布回执。权限限门禁历史只读，allow_history_query与DSS_COMMANDS_ENABLED须分别显式开启；两种状态模式及设备MQTT权限说明保持不变。
