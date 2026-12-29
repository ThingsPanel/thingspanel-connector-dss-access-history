# 大华 DSS 门禁历史只读连接器

通过 HTTPS 查询 DSS 门禁历史记录，按已知门点 ID 筛选，并经 ThingsPanel 托管绑定和 MQTT 上报脱敏事件。适用于验证门禁历史数据接入，当前为**社区接口参考的实验版本**，尚未验证真实 DSS build，不代表大华官方认证或全系列兼容。

## 支持范围

| 能力 | 当前支持 | 边界 |
|---|---|---|
| HTTPS 登录 | 两阶段挑战登录，HTTP401最多重新登录并重试一次 | clientType固定WINPC_V2；会话上限、登出和续期需按实际版本确认 |
| 历史记录 | 指定起始时间，分页查询后按channelId筛选 | pageData/id/alarmTime/channelId及Unix秒语义来自社区实现 |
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
docker build -t local/dss-access-history:0.1.0-experimental .
```

`device-connector.yaml` 为安装草案，HTTP端口9001、健康检查`/health`、connectorKey为`dss-access-history`。镜像未发布，草案不是已签名安装条目；Docker构建和正式Agent安装尚未验证。部署方选择专属持久卷，或在无可写卷的环境显式设置 `DSS_STATE_DIR=:memory:`，并单独注入托管运行身份、MQTT地址及隐私密钥。容器运行用户为UID10001，状态目录应由该用户拥有，权限0700；推荐只读根文件系统和独立可写状态卷。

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

健康接口只证明SDK进程存活，不证明上游或采集正常。不要在命令行、日志或公开清单中填写真实密码、运行token或隐私密钥。

## 接入配置与示例

在平台接入点填写以下字符串字段，保存后选择配置发现返回的设备进行绑定：

```json
{
  "base_url": "https://dss.example.com:443",
  "username": "<只读账号>",
  "password": "<通过受控表单填写>",
  "dss_build": "<准确产品及完整build>",
  "channel_id": "<已确认的门点ID>",
  "start_unix": "<开始补采的正整数Unix秒>"
}
```

base_url只接受HTTPS origin，不接受URL内嵌凭据、路径、查询或片段。填写dss_build用于记录与隔离配置，不表示该版本已经验证。必须事先确认门禁模块、API许可和只读账号权限，并取得对应版本的响应样本。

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

## 测试

```sh
GOMAXPROCS=2 go test -race -count=1 ./...
GOMAXPROCS=2 go vet ./...
```



## 绑定变更通知

支持 SDK 通知入口 `/api/v1/plugin/notification`、兼容入口 `/api/v1/notify/event` 及断开入口 `/api/v1/device/disconnect`。这些入口仅唤醒托管绑定回读，不以通知正文中的身份或配置建立绑定；不提供旧版设备新增、删除、配置变更路由或下行控制。

## 许可证

独立新增代码采用[MIT](LICENSE)，未复制厂商SDK、受限文档或社区JS。SDK v1.1.0保留Apache-2.0补授权，Paho v1.5.0保留EPL-2.0 OR BSD-3-Clause，WebSocket v1.5.3及Go扩展包各保留原声明；详见[第三方来源](THIRD_PARTY.md)与`licenses/`。MIT不覆盖或重授权第三方代码、厂商软件、商标或API使用权。
