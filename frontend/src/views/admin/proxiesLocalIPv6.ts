export function isIPv6Literal(value: string): boolean {
  if (!/^[0-9a-f:]+$/i.test(value) || !value.includes(':')) return false
  try {
    const host = new URL(`http://[${value}]/`).hostname
    return host.startsWith('[') && !host.toLowerCase().startsWith('[::ffff:')
  } catch { return false }
}
