export default {
  "networkTraffic": {
    "title": "WAN traffic",
    "description": "Inbound and outbound traffic on the server WAN interface. Administrators only. Loopback excluded; five-minute samples are not billing usage.",
    "refresh": "Refresh",
    "filters": "Traffic filters",
    "range": "Time range",
    "ranges": {
      "1h": "Last hour",
      "24h": "Last 24 hours",
      "7d": "Last 7 days",
      "30d": "Last 30 days",
      "custom": "Custom"
    },
    "direction": "Direction",
    "both": "Inbound and outbound",
    "rx": "Received / inbound",
    "tx": "Sent / outbound",
    "granularity": "Granularity",
    "fiveMinutes": "5 minutes",
    "hour": "Hourly",
    "day": "Daily",
    "start": "Start",
    "end": "End (exclusive)",
    "apply": "Apply filters",
    "timezone": "Times shown in {timezone}; buckets align to UTC. Range expands to five-minute boundaries, up to 31 days.",
    "observedOnly": "Observed bytes only; missing traffic is not estimated",
    "coverage": "Sampling coverage",
    "seconds": "{covered} / {expected} expected seconds covered",
    "states": {
      "complete": "Complete",
      "partial": "Partial sample",
      "missing": "Missing data"
    },
    "missingNotice": "Missing intervals are not zero; chart gaps mean no samples.",
    "currentNotice": "The current bucket is still accumulating.",
    "chartTitle": "Traffic trend · bytes per bucket",
    "empty": "No samples in this range. History before collection began is not filled with zero.",
    "chartNote": "Blue: inbound. Purple: outbound. Amber points: partial samples. Values are bucket byte totals, not instantaneous rates.",
    "recentBuckets": "Latest 48 buckets",
    "time": "Bucket start",
    "state": "Sampling status",
    "current": "Current bucket",
    "updated": "Data refreshed: {time}",
    "invalidRange": "Choose valid start and end times within 31 days and no later than now.",
    "loadFailed": "WAN traffic could not be loaded. Check administrator access or try again."
  }
}
