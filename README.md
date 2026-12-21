<p align="center">
  <img src="web/public/favicon.svg" width="96" alt="VoCat-sip">
</p>

<h1 align="center">VoCat-sip</h1>

<p align="center">
  <img alt="Go" src="https://img.shields.io/badge/Go-1.25-00ADD8?style=flat-square&logo=go&logoColor=white">
  <img alt="React" src="https://img.shields.io/badge/React-19-61DAFB?style=flat-square&logo=react&logoColor=111111">
  <img alt="TypeScript" src="https://img.shields.io/badge/TypeScript-5.8-3178C6?style=flat-square&logo=typescript&logoColor=white">
  <img alt="Vite" src="https://img.shields.io/badge/Vite-7-646CFF?style=flat-square&logo=vite&logoColor=white">
  <img alt="Tailwind CSS" src="https://img.shields.io/badge/Tailwind_CSS-3-06B6D4?style=flat-square&logo=tailwindcss&logoColor=white">
  <img alt="SQLite" src="https://img.shields.io/badge/SQLite-Embedded-003B57?style=flat-square&logo=sqlite&logoColor=white">
</p>

<p align="center">
  <img alt="Linux" src="https://img.shields.io/badge/Linux-amd64_%7C_arm64_%7C_armv7-FCC624?style=flat-square&logo=linux&logoColor=111111">
  <img alt="Host IMS" src="https://img.shields.io/badge/Host_IMS-VoLTE_%2B_SMSoIP-0EA5E9?style=flat-square">
  <img alt="SIP Gateway" src="https://img.shields.io/badge/SIP_Gateway-Built--in_%7C_Asterisk-7B1FA2?style=flat-square">
  <img alt="eSIM" src="https://img.shields.io/badge/eSIM-LPA_%2F_eUICC-009688?style=flat-square">
  <img alt="GitHub Actions" src="https://img.shields.io/badge/GitHub_Actions-Auto_Release-2088FF?style=flat-square&logo=githubactions&logoColor=white">
</p>

**VoCat-sip fork 自 [MengMengCode/VoCat](https://github.com/MengMengCode/VoCat)，由 [unikgyd](https://github.com/unikgyd) 维护**，作为 [VoWin](https://github.com/unikgyd/VoWin) 的 Linux 端实现。

> [!IMPORTANT]
> **本仓库相比上游 VoCat 多出来的核心能力就是两项：**
> 1. **SIP 网关（SIP Gateway）**：内置 **VoCat 自带 SIP**（软电话直连注册）和 **对接 Asterisk**（固定 UDP PJSIP 中继）两种模式，桥接蜂窝 / VoWiFi 语音通话与短信。
> 2. **Host IMS（主机级蜂窝 IMS）**：在 Linux 主机侧直接承载蜂窝 VoLTE 语音（RTP / AMR-NB）与 SMSoIP（基于 QMI / QMAP），不依赖 VoWiFi，支持多模组独立运行与崩溃 / 重启自愈。

### VoCat 与 VoCat-sip 对比

| 能力 | 上游 VoCat | VoCat-sip（本仓库） |
| --- | --- | --- |
| 模组发现 / 射频 / AT / USSD / eSIM / 短信 / 通知 / VoWiFi | 支持 | **完整保留** |
| **SIP 网关（VoCat 自带 SIP 分机）** | 无 | **新增**：软电话直连注册、多线路前缀选线、语音与短信桥接 |
| **SIP 网关（对接 Asterisk / FreePBX）** | 无 | **新增**：固定 UDP 中继、双向 Digest 认证（SHA-256 / MD5）、逐线外呼与来电路由 |
| **Host IMS（主机级蜂窝 VoLTE + SMSoIP）** | 无 | **新增**：主机端 QMI / QMAP + IMS 会话 + AMR-NB 媒体 + 死锁/重启自愈 |
| **网页电话 / 自动接听 / 留言播放 / 双向录音** | 无 | **新增**：浏览器接管、stereo WAV 录音、RTCP 统计 |
| **独立数据所有权（Data Owner）** | 无 | **新增**：按 ICCID 独立蜂窝/Wi-Fi 策略、重启/异常清理屏障 |

<p align="center">
  <img src="img/image.png" alt="VoCat-sip device overview">
  <img src="img/image-1.png" alt="VoCat-sip management interface">
</p>

---

## AI Agent 友好的 SIP 配置教程

本节按 **可执行、无歧义** 的方式编写，既适合人工操作，也方便 AI Agent 直接通过 API 和配置文件完成部署。

### 1. 模式选择

在 Web 界面进入 **设置 → SIP 网关服务**，界面已拆分为两种清晰模式：

- **VoCat 自带 SIP**（`builtin`）：软电话（Linphone / Zoiper / MicroSIP / Baresip 等）直接注册到 VoCat，适合单人或小团队快速使用。
- **对接 Asterisk**（`asterisk`）：VoCat 通过固定 UDP 中继与 Asterisk / FreePBX 互通，适合已有 PBX 或需要统一分机、拨号计划、振铃组的场景。

### 2. API 接口与认证速查

| 用途 | 方法与路径 | 说明 |
| --- | --- | --- |
| 登录获取会话 | `POST /api/auth/login` | Body: `{"username":"admin","password":"..."}`，返回 Cookie 及 `csrf_token` |
| 查询模组 `device_id` | `GET /api/devices` | 取出要绑定的模组 `id`（如 `ct-host`） |
| 读取 SIP 配置与状态 | `GET /api/settings/sip` | 返回 `data.config` 和 `data.status`（包含 `running`、`peer.state`、`bindings`） |
| 保存并生效 SIP 配置 | `PUT /api/settings/sip` | **写请求必须携带 Cookie 和请求头 `X-CSRF-Token: <csrf_token>`** |

> [!TIP]
> 后端 API 的 JSON 字段统一使用 `snake_case`。前端会自动在 `camelCase` 与 `snake_case` 之间转换，但直接调用 `PUT /api/settings/sip` 时必须使用下方模板中的 `snake_case` 字段名。

示例（登录 + 获取 CSRF + 读取模组）：

```bash
BASE_URL="http://127.0.0.1:7575"
COOKIE_JAR="/tmp/vocat.cookies"

CSRF=$(curl -fsS -c "$COOKIE_JAR" -X POST "$BASE_URL/api/auth/login" \
  -H "Content-Type: application/json" \
  -d '{"username":"admin","password":"<YOUR_ADMIN_PASSWORD>"}' \
  | python3 -c "import sys,json; print(json.load(sys.stdin)['data']['csrf_token'])")

curl -fsS -b "$COOKIE_JAR" "$BASE_URL/api/devices" | python3 -m json.tool
```

### 3. 硬性校验规则（AI Agent 必读）

严格对应 `internal/sipgateway/config.go`、`peer_config.go` 与 `carrier_policy.go`：

1. **密码长度**：所有 SIP 密码（分机密码、`inbound_auth.password`、`outbound_auth.password`）必须为 **12–128 字节**。
2. **分机号格式**：本地分机 `accounts[*].username` 必须为 **2–12 位纯数字**（`^[0-9]{2,12}$`），不可重复。
3. **固定中继端点**：`peer.endpoint` 必须是 **可信内网或回环字面量 `IP:端口`**（如 `10.0.0.2:5060`、`127.0.0.1:5060`、`[::1]:5060`），**禁止域名或 `sip:` URI**；必须与 `listen` 同协议族、不能指向 `listen` 自身，且必须被 `allowed_cidrs` 覆盖。
4. **通话桥接三开关**：无论是内置分机还是 Asterisk 中继，走模组外呼/接听都必须同时开启：
   - `calls_enabled: true`
   - `carrier_enabled: true`
   - 对应线路 `carrier_lines[*].allow_outgoing: true` / `allow_incoming: true`
5. **短信桥接开关**：手机短信桥接使用 `sms_enabled: true` 及线路 `allow_sms_send` / `allow_sms_receive`；`messages_enabled` 仅用于内部分机之间互发文本消息，**不走 SIM**。
6. **Asterisk 出站凭据必填条件**：只要启用 `allow_calls_from_peer`、`allow_calls_to_peer` 或 `allow_sms_to_peer` 中的任意一项，就必须配置 `peer.outbound_auth`（含 `username`、`realm`、`password`、`algorithms`）。原因是模组先挂断时，VoCat 需向 Asterisk 发起带 Digest 认证的 `BYE`。
7. **入站目标格式**：`peer.incoming_routes[*].call_target` 和 `sms_target` 只能填**裸 user 部分**（如 `"600"`），不要填 `sip:600@10.0.0.2`。
8. **修改 `realm` 的副作用**：修改 `realm` 会让已保存的本地分机密码和 `peer.inbound_auth` 密码全部失效，提交时必须重传对应明文密码。

---

### 4. 模式一：VoCat 自带 SIP（Built-in SIP）

#### Web UI 步骤

1. 打开 **设置 → SIP 网关服务**，打开右上角总开关。
2. 选择部署模式：**VoCat 自带 SIP**。
3. 确认监听地址（默认 `0.0.0.0:5060`）。
4. 在 **分机账号** 中添加分机（如 `1001`，密码 ≥ 12 字节），打开该分机的 **分机通话** / **收发分机消息**。
5. 开启 **分机通话**（`calls_enabled`）与 **模组通话桥接**（`carrier_enabled`），添加模组线路并勾选 **允许该线路外呼** / **来电通知分机** 及目标分机。
6. 若需短信桥接，开启 **手机短信桥接**（`sms_enabled`），按卡勾选发送与接收分机。
7. 点击 **保存 SIP 配置**。

#### API JSON 模板（`PUT /api/settings/sip`）

将 `<DEVICE_ID>` 和 `<STRONG_PASSWORD_12+_CHARS>` 替换为实际值：

```json
{
  "enabled": true,
  "listen": "0.0.0.0:5060",
  "realm": "vocat",
  "identity_domain": "",
  "algorithm": "SHA-256",
  "allowed_cidrs": [
    "127.0.0.0/8",
    "10.0.0.0/8",
    "172.16.0.0/12",
    "192.168.0.0/16",
    "::1/128",
    "fc00::/7"
  ],
  "messages_enabled": true,
  "calls_enabled": true,
  "carrier_enabled": true,
  "sms_enabled": true,
  "accounts": [
    {
      "username": "1001",
      "display_name": "Phone 1",
      "password": "<STRONG_PASSWORD_12+_CHARS>",
      "has_password": false,
      "allow_messages": true,
      "allow_calls": true,
      "outgoing_lines": ["<DEVICE_ID>"],
      "sms_send_lines": ["<DEVICE_ID>"]
    }
  ],
  "carrier_lines": [
    {
      "device_id": "<DEVICE_ID>",
      "label": "Line 1",
      "prefix": "81",
      "default": true,
      "allow_outgoing": true,
      "allow_incoming": true,
      "incoming_extensions": ["1001"],
      "country_code": "86",
      "national_number_length": 11,
      "allow_sms_send": true,
      "allow_sms_receive": true,
      "sms_recipients": ["1001"]
    }
  ],
  "peer": null
}
```

#### 软电话注册参数

| 参数 | 值 |
| --- | --- |
| 传输协议 | UDP（仅限可信内网或 VPN） |
| 服务器 / 出站代理 | `<VOCAT_HOST_IP>:5060` |
| 域名 / Realm | `vocat`（或高级设置中修改后的值） |
| 用户名 | `1001` |
| 密码 | 上述分机密码 |
| 拨号示例 | 拨 `+8613800138000` 或按前缀 `8113800138000`（若配置 `country_code` 与 `national_number_length` 可直拨国内号码） |

> [!NOTE]
> 部分旧版软电话不支持 SHA-256 Digest 认证。若注册一直返回 `401`，请在 **高级设置** 中将 `algorithm` 切换为 `MD5`。

---

### 5. 模式二：对接 Asterisk（PJSIP Trunk）

#### 端口规划

- 如果 **Asterisk 与 VoCat-sip 部署在同一台主机**：Asterisk 通常占用 `UDP 5060`，请把 VoCat-sip 的 `listen` 改为 **`0.0.0.0:5062`**，`peer.endpoint` 填 `<HOST_IP>:5060`。
- 如果 **不在同一台主机**：两者均可使用 `5060`，分别填写对方内网 IP 与端口。

#### Web UI 步骤

1. 打开 **设置 → SIP 网关服务**，打开右上角总开关。
2. 选择部署模式：**对接 Asterisk**。
3. 将 **监听地址** 设为 `0.0.0.0:5062`（同机部署时避免与 Asterisk `5060` 冲突）。
4. 在 **模组通话桥接** 中添加模组线路（UI 会自动同步开启 `calls_enabled`）。
5. 在 **Asterisk 中继配置** 中填写：
   - **固定中继端点**：如 `10.0.0.2:5060`
   - **入站认证（Asterisk → VoCat）**：`username` / `password`（≥ 12 字节，使用 VoCat 的 `realm`）
   - **出站认证（VoCat → Asterisk）**：`username` / `realm` / `password`（≥ 12 字节）与允许算法（Asterisk 常用 `MD5` 或 `SHA-256`）
   - 打开需要的方向权限（`允许 Asterisk 使用模组外呼`、`允许模组来电通知 Asterisk` 等）
   - 在 **逐线授权与入站目标** 中打开对应线路外呼/短信开关，并填写 **来电目标 user**（例如 `600`）。UI 会自动同步开启对应模组线路权限。
6. 点击 **保存 SIP 配置**。

#### API JSON 模板（`PUT /api/settings/sip`）

将 `<HOST_IP>`、`<DEVICE_ID>`、`<INBOUND_PASS_12+>`、`<OUTBOUND_PASS_12+>` 替换为实际值：

```json
{
  "enabled": true,
  "listen": "0.0.0.0:5062",
  "realm": "vocat",
  "identity_domain": "",
  "algorithm": "MD5",
  "allowed_cidrs": [
    "127.0.0.0/8",
    "10.0.0.0/8",
    "172.16.0.0/12",
    "192.168.0.0/16",
    "::1/128",
    "fc00::/7"
  ],
  "messages_enabled": false,
  "calls_enabled": true,
  "carrier_enabled": true,
  "sms_enabled": true,
  "accounts": [],
  "carrier_lines": [
    {
      "device_id": "<DEVICE_ID>",
      "label": "Line 1",
      "prefix": "81",
      "default": true,
      "allow_outgoing": true,
      "allow_incoming": true,
      "incoming_extensions": [],
      "country_code": "86",
      "national_number_length": 11,
      "allow_sms_send": true,
      "allow_sms_receive": true,
      "sms_recipients": []
    }
  ],
  "peer": {
    "enabled": true,
    "endpoint": "<HOST_IP>:5060",
    "inbound_auth": {
      "username": "asterisk-in",
      "password": "<INBOUND_PASS_12+>",
      "has_password": false
    },
    "outbound_auth": {
      "username": "vocat-out",
      "realm": "asterisk",
      "password": "<OUTBOUND_PASS_12+>",
      "has_password": false,
      "algorithms": ["SHA-256", "MD5"]
    },
    "allow_calls_from_peer": true,
    "allow_sms_from_peer": true,
    "allow_calls_to_peer": true,
    "allow_sms_to_peer": true,
    "outgoing_lines": ["<DEVICE_ID>"],
    "sms_send_lines": ["<DEVICE_ID>"],
    "incoming_routes": [
      {
        "device_id": "<DEVICE_ID>",
        "call_target": "600",
        "sms_target": "600"
      }
    ]
  }
}
```

#### Asterisk `/etc/asterisk/pjsip.conf` 模板

请核对凭据对应关系：
- `vocat-outbound-auth`（Asterisk → VoCat）对应 VoCat 的 **`peer.inbound_auth`** 与 VoCat 的 **`realm`**。
- `vocat-inbound-auth`（VoCat → Asterisk）对应 VoCat 的 **`peer.outbound_auth`** 与 Asterisk 的 **`realm`**（默认 `asterisk`）。

```ini
[global]
type=global
default_realm=asterisk

[transport-udp]
type=transport
protocol=udp
bind=0.0.0.0:5060

; ===== 对接 VoCat-sip 中继 =====
[vocat]
type=endpoint
transport=transport-udp
context=from-vocat
disallow=all
allow=ulaw,alaw
aors=vocat
outbound_auth=vocat-outbound-auth
auth=vocat-inbound-auth
direct_media=no
rtp_symmetric=yes
force_rport=yes
rewrite_contact=yes

[vocat]
type=aor
contact=sip:<VOCAT_IP>:5062
qualify_frequency=0

[vocat]
type=identify
endpoint=vocat
match=<VOCAT_IP>

; Asterisk 呼向 VoCat 时使用的凭据（必须等于 VoCat peer.inbound_auth）
[vocat-outbound-auth]
type=auth
auth_type=userpass
username=asterisk-in
password=<INBOUND_PASS_12+>
realm=vocat

; VoCat 呼向 Asterisk（及 BYE 认证）时使用的凭据（必须等于 VoCat peer.outbound_auth）
[vocat-inbound-auth]
type=auth
auth_type=userpass
username=vocat-out
password=<OUTBOUND_PASS_12+>
realm=asterisk

; ===== 示例内部分机 101 / 102 =====
[101]
type=endpoint
transport=transport-udp
context=from-internal
disallow=all
allow=ulaw,alaw
auth=101-auth
aors=101
direct_media=no
rtp_symmetric=yes
force_rport=yes
rewrite_contact=yes

[101-auth]
type=auth
auth_type=userpass
username=101
password=<EXT_101_PASSWORD>

[101]
type=aor
max_contacts=2

[102]
type=endpoint
transport=transport-udp
context=from-internal
disallow=all
allow=ulaw,alaw
auth=102-auth
aors=102
direct_media=no
rtp_symmetric=yes
force_rport=yes
rewrite_contact=yes

[102-auth]
type=auth
auth_type=userpass
username=102
password=<EXT_102_PASSWORD>

[102]
type=aor
max_contacts=2
```

#### Asterisk `/etc/asterisk/extensions.conf` 模板

```ini
[from-internal]
; 分机互打
exten => _10X,1,NoOp(Internal call to ${EXTEN})
 same => n,Dial(PJSIP/${EXTEN},30)
 same => n,Hangup()

; 前缀 81 + 号码走 VoCat 对应线路外呼（如 8110000 或 81+8613800138000）
exten => _81.,1,NoOp(Outbound via VoCat line prefix 81: ${EXTEN})
 same => n,Dial(PJSIP/${EXTEN}@vocat,60)
 same => n,Hangup()

; 如有多条线路，继续添加前缀 82 / 83 ...
; exten => _82.,1,Dial(PJSIP/${EXTEN}@vocat,60)
;  same => n,Hangup()

[from-vocat]
; 对应 VoCat peer.incoming_routes[*].call_target = "600"
exten => 600,1,NoOp(Incoming cellular call from ${CALLERID(all)})
 same => n,Dial(PJSIP/101&PJSIP/102,45)
 same => n,Hangup()
```

#### 验收命令清单

```bash
# 1) 重新加载 Asterisk 配置
asterisk -rx "module reload res_pjsip.so"
asterisk -rx "dialplan reload"
asterisk -rx "pjsip show endpoints"

# 2) 检查 VoCat-sip 运行状态（确认 running=true 且 peer.state="configured"）
curl -fsS -b /tmp/vocat.cookies "$BASE_URL/api/settings/sip" \
  | python3 -c "import sys,json; s=json.load(sys.stdin)['data']['status']; print(json.dumps(s, indent=2, ensure_ascii=False))"
```

---

## Host IMS 与部署

VoCat-sip 新增的 **Host IMS** 在 Linux 主机端直接承载蜂窝 IMS（VoLTE 语音与 SMSoIP），无需依赖 VoWiFi：

- 核心依赖：`ModemManager`（保持可用）、`libqmi-utils`（`qmi-proxy` / `qmicli`）、`libopencore-amrnb0`（AMR-NB 编解码）。
- 推荐以 **Docker 硬件访问模式** 部署：

```bash
# 初始化管理员（仅空数据库首次执行）
read -rsp "Admin password: " VOCAT_BOOTSTRAP_PASSWORD; echo
printf '%s\n' "$VOCAT_BOOTSTRAP_PASSWORD" | docker run --rm -i \
  --user 0:0 \
  -v vocat-data:/opt/vocat/data \
  --entrypoint /opt/vocat/bin/vocat \
  vocat-sip:local bootstrap-admin
unset VOCAT_BOOTSTRAP_PASSWORD

# 启动容器
sudo install -d -m 0700 /run/vocat
docker run -d \
  --name vocat \
  --restart unless-stopped \
  --network host \
  --pid host \
  --privileged \
  --user 0:0 \
  -v vocat-data:/opt/vocat/data \
  -v /dev:/dev \
  -v /sys:/sys:ro \
  -v /run/dbus:/run/dbus:ro \
  -v /run/vocat:/run/vocat \
  -v /run/lock:/run/lock \
  vocat-sip:local
```

详细文档（均位于本仓库 `docs/`）：

- **Host IMS**：[Host IMS 边界说明](docs/HOST_IMS.md) · [应用集成](docs/HOST_IMS_APPLICATION.md) · [部署与 ModemManager 策略](docs/HOST_IMS_DEPLOYMENT.md) · [重启与故障恢复](docs/HOST_IMS_RECOVERY.md) · [独立数据所有权](docs/DATA_OWNER.md)
- **SIP 网关**：[SIP 网关设计](docs/SIP_GATEWAY.md) · [外呼](docs/CARRIER_OUTGOING.md) · [来电](docs/CARRIER_INCOMING.md) · [短信桥接](docs/CARRIER_SMS.md) · [DTMF](docs/SIP_DTMF.md)
- **通话与媒体**：[网页电话](docs/WEB_PHONE.md) · [USB 模组语音](docs/MODULE_VOICE.md) · [AMR 媒体](docs/AMR_MEDIA.md) · [通话保持/恢复](docs/IMS_CALL_HOLD.md) · [RTCP 统计](docs/RTCP.md) · [自动接听与留言](docs/AUTO_ANSWER.md) · [通话录音](docs/CALL_RECORDINGS.md)
- **运维与更多**：[部署、备份与回滚手册](docs/DEPLOYMENT_RUNBOOK.zh-CN.md) · [短信查询 API](docs/SMS_API.md) · [IPCC 导入](docs/CARRIER_IPCC_IMPORT.md) · [功能清单](docs/FEATURE_UNION.md)

---

## 下载与自动发布（GitHub Releases）

每次推送代码到 `main` 分支（或推送 `v*` 标签），[`.github/workflows/release.yml`](.github/workflows/release.yml) 会自动完成前端测试构建、Go 静态检查、交叉编译并发布 GitHub Release，覆盖常见 Linux 指令集：

| 平台 | 标准版本（glibc + AMR-NB） | 静态版本（musl / OpenWrt） |
| --- | --- | --- |
| Linux x86_64 | `vocat-linux-amd64` | `vocat-linux-amd64-static` |
| Linux ARM64 | `vocat-linux-arm64` | `vocat-linux-arm64-static` |
| Linux ARMv7 (armhf) | `vocat-linux-armv7` | `vocat-linux-armv7-static` |

每个 Release 同时附带 `SHA256SUMS`、`LICENSE` 与 `NOTICE`。

校验并手动安装示例：

```bash
sha256sum -c SHA256SUMS --ignore-missing
sudo install -d -m 0755 /opt/vocat/bin /opt/vocat/data
sudo install -m 0755 vocat-linux-amd64 /opt/vocat/bin/vocat
sudo env VOCAT_DATABASE_PATH=/opt/vocat/data/vocat.db /opt/vocat/bin/vocat serve
```

自更新（指向本仓库）：

```bash
sudo vocat update --repo unikgyd/VoCat-sip
```

---

## 环境变量

| 变量名 | 默认值 | 说明 |
| --- | --- | --- |
| `VOCAT_ADDR` | `0.0.0.0:7575` | HTTP 管理界面监听地址 |
| `VOCAT_DATABASE_PATH` | `./data/vocat.db` | SQLite 数据库路径 |
| `VOCAT_SESSION_TTL` | `24h` | 会话有效期 |
| `VOCAT_SECURE_COOKIES` | `false` | HTTPS 部署时设为 `true` |
| `VOCAT_SHUTDOWN_TIMEOUT` | `10s` | 优雅退出超时 |
| `VOCAT_MAX_REQUEST_BODY_BYTES` | `1048576` | 最大 API 请求体字节数 |
| `VOCAT_REPO` | `MengMengCode/VoCat` | 自更新默认仓库，建议使用 `unikgyd/VoCat-sip` |
| `GITHUB_TOKEN` | 空 | 私有仓库或提高 GitHub API 配额时使用 |

---

## 致谢与赞助

- [MengMengCode/VoCat](https://github.com/MengMengCode/VoCat) — 上游原项目
- [unikgyd/VoWin](https://github.com/unikgyd/VoWin) — Windows 端与 Linux 能力对齐参考
- [Nodeseek.com](https://www.nodeseek.com) · [Linux.do](https://linux.do) · [iniwex5](https://github.com/iniwex5)

维护者赞助信息见 [docs/SUPPORT.md](docs/SUPPORT.md) / [docs/SUPPORT.zh-CN.md](docs/SUPPORT.zh-CN.md)。

- 社区：[GitHub Issues](https://github.com/unikgyd/VoCat-sip/issues) · [Telegram](https://t.me/VoWindows1) · [X / Twitter @Unikgyd99](https://x.com/Unikgyd99)

## 许可

请见 [LICENSE](LICENSE)。
