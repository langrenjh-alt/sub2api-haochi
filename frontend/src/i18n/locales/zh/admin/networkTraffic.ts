export default {
  "networkTraffic": {
    "title": "外网流量",
    "description": "服务器外网接口的接收与发送流量。仅管理员可见；不包含本机回环，数据来自每5分钟采样，不等同于账单用量。",
    "refresh": "刷新",
    "filters": "流量筛选",
    "range": "时间范围",
    "ranges": {
      "1h": "最近1小时",
      "24h": "最近24小时",
      "7d": "最近7天",
      "30d": "最近30天",
      "custom": "自定义"
    },
    "direction": "方向",
    "both": "接收与发送",
    "rx": "接收 / 入站",
    "tx": "发送 / 出站",
    "granularity": "统计粒度",
    "fiveMinutes": "5分钟",
    "hour": "小时",
    "day": "天",
    "start": "开始时间",
    "end": "结束时间（不含）",
    "apply": "应用筛选",
    "timezone": "时间显示为 {timezone}；统计桶按 UTC 对齐。范围扩展至5分钟边界，最多31天。",
    "observedOnly": "仅累计实际采样字节，不估算缺失流量",
    "coverage": "采样覆盖率",
    "seconds": "已覆盖 {covered} / 应覆盖 {expected} 秒",
    "states": {
      "complete": "采样完整",
      "partial": "部分采样",
      "missing": "缺失数据"
    },
    "missingNotice": "缺失区间不按0计；图表断点表示没有采样。",
    "currentNotice": "当前桶仍在累计，尚未结束。",
    "chartTitle": "流量趋势 · 每桶字节数",
    "empty": "该范围尚无采样数据。采集启动前的历史不会被补为0。",
    "chartNote": "蓝色为入站，紫色为出站；橙色点表示部分采样。不同粒度的值是桶内字节总量，不是瞬时速率。",
    "recentBuckets": "最近48个统计桶",
    "time": "桶开始时间",
    "state": "采样状态",
    "current": "当前桶",
    "updated": "数据刷新时间：{time}",
    "invalidRange": "请选择有效的开始和结束时间，范围不超过31天且不晚于当前时间。",
    "loadFailed": "加载外网流量失败，请检查管理员权限或稍后重试。"
  }
}
