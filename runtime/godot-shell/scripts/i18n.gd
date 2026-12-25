extends RefCounted

# Shared BCP 47 localization helper and cached CJK SystemFont (no bundled TTF bloat).
static var _cjk_font: SystemFont = null

const STRINGS := {
	"zh-CN": {
		"lobby_pedestal": "%s\n模式：%s | 风险：%s",
		"lobby_hud": "设备：%s  |  模式：%s  |  场次：%s  |  安全：%s",
		"lobby_controls": "操作：WASD/方向键移动 · 点击转动视角或 Q/E 转向 · 点击/F/空格交互 · ESC 释放光标",
		"estop_banner": "急停已激活\n请保持原地不动，等待工作人员协助。",
		"estop_banner_reason": "急停已激活（%s）\n请保持原地不动，等待工作人员协助。",
		"banner_critical": "严重防撞停止 — 队友距离过近（<0.9m）",
		"banner_oob": "超出安全区域 — 请退回场地内",
		"banner_warning": "接近预警 — 附近检测到其他玩家",
		"banner_near_wall": "接近场地边界",
		"interact_default": "交互",
	},
	"en": {
		"lobby_pedestal": "%s\nMode: %s | Risk: %s",
		"lobby_hud": "Device: %s  |  Mode: %s  |  Session: %s  |  Safety: %s",
		"lobby_controls": "Controls: WASD/Arrows move · Click-look or Q/E turn · Click/F/Space interact · ESC free cursor",
		"estop_banner": "EMERGENCY STOP ACTIVE\nPlease remain still and wait for staff.",
		"estop_banner_reason": "EMERGENCY STOP ACTIVE (%s)\nPlease remain still and wait for staff.",
		"banner_critical": "CRITICAL COLLISION STOP — Peer too close (<0.9m)",
		"banner_oob": "OUT OF BOUNDS — Step back into play zone",
		"banner_warning": "PROXIMITY WARNING — Nearby peer detected",
		"banner_near_wall": "NEAR BOUNDARY WALL",
		"interact_default": "Interact",
	},
}

const ENUMS := {
	"zh-CN": {
		"idle": "空闲",
		"stage": "准备",
		"staging": "准备中",
		"ready": "就绪",
		"running": "运行中",
		"paused": "已暂停",
		"completed": "已完成",
		"fault": "故障",
		"emergency_stop": "急停",
		"none": "安全",
		"warning": "预警",
		"critical": "危险",
		"degraded": "降级",
		"lost": "丢跟",
		"stale": "超时",
	},
	"en": {
		"idle": "idle",
		"stage": "stage",
		"staging": "staging",
		"ready": "ready",
		"running": "running",
		"paused": "paused",
		"completed": "completed",
		"fault": "fault",
		"emergency_stop": "emergency_stop",
		"none": "none",
		"warning": "warning",
		"critical": "critical",
		"degraded": "degraded",
		"lost": "lost",
		"stale": "stale",
	},
}

static func get_cjk_font() -> SystemFont:
	if _cjk_font == null:
		_cjk_font = SystemFont.new()
		_cjk_font.font_names = PackedStringArray([
			"PingFang SC",
			"Hiragino Sans GB",
			"Noto Sans CJK SC",
			"Source Han Sans SC",
			"Droid Sans Fallback",
			"Microsoft YaHei",
			"sans-serif",
		])
		_cjk_font.multichannel_signed_distance_field = false
	return _cjk_font

static func normalize_locale(raw: String) -> String:
	var cleaned: String = raw.strip_edges().replace("_", "-")
	if cleaned == "":
		cleaned = OS.get_locale().replace("_", "-")
	if cleaned.to_lower().begins_with("zh"):
		return "zh-CN"
	return "en"

static func t(locale: String, key: String, args: Array = []) -> String:
	var loc: String = normalize_locale(locale)
	var table: Dictionary = STRINGS[loc]
	var tpl: String = str(table.get(key, STRINGS["en"].get(key, key)))
	if args.size() > 0:
		return tpl % args
	return tpl

static func label_enum(locale: String, val: String) -> String:
	var loc: String = normalize_locale(locale)
	var table: Dictionary = ENUMS[loc]
	return str(table.get(val, val))
