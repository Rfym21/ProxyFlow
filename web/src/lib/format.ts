// 国家/地区代码到中文名称的映射与展示辅助

const REGION_NAMES: Record<string, string> = {
  CN: '中国大陆',
  HK: '中国香港',
  TW: '中国台湾',
  MO: '中国澳门',
  US: '美国',
  JP: '日本',
  KR: '韩国',
  SG: '新加坡',
  GB: '英国',
  DE: '德国',
  FR: '法国',
  NL: '荷兰',
  CA: '加拿大',
  AU: '澳大利亚',
  RU: '俄罗斯',
  IN: '印度',
  BR: '巴西',
  IT: '意大利',
  ES: '西班牙',
  SE: '瑞典',
  CH: '瑞士',
  FI: '芬兰',
  NO: '挪威',
  DK: '丹麦',
  PL: '波兰',
  IE: '爱尔兰',
  TR: '土耳其',
  AE: '阿联酋',
  IL: '以色列',
  VN: '越南',
  TH: '泰国',
  MY: '马来西亚',
  ID: '印度尼西亚',
  PH: '菲律宾',
  MX: '墨西哥',
  AR: '阿根廷',
  ZA: '南非',
  UA: '乌克兰',
  CZ: '捷克',
  AT: '奥地利',
  BE: '比利时',
  PT: '葡萄牙',
  NZ: '新西兰',
  CL: '智利',
  RO: '罗马尼亚',
  HU: '匈牙利',
}

export function regionName(code: string): string {
  if (!code) return '未知地区'
  return REGION_NAMES[code.toUpperCase()] || code.toUpperCase()
}

export function flagEmoji(code: string): string {
  if (!code || code.length !== 2) return '🌐'
  const upper = code.toUpperCase()
  return String.fromCodePoint(
    ...[...upper].map((c) => 0x1f1e6 + (c.charCodeAt(0) - 65)),
  )
}

export function timeAgo(unixSeconds: number): string {
  if (!unixSeconds) return '—'
  const diff = Math.max(0, Math.floor(Date.now() / 1000) - unixSeconds)
  if (diff < 60) return `${diff} 秒前`
  if (diff < 3600) return `${Math.floor(diff / 60)} 分钟前`
  if (diff < 86400) return `${Math.floor(diff / 3600)} 小时前`
  return `${Math.floor(diff / 86400)} 天前`
}
