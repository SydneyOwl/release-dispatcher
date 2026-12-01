export interface Limits {
  scriptSeconds: number
  scriptSourceKiB: number
  scriptChunkKiB: number
  scriptReadMiB: number
  scriptMemoryMiB: number
  scriptZIPEntries: number
  desktopUploadMiB: number
}

export interface GlobalSettings {
  revision: number
  values: Limits
  defaults: Limits
  bounds: Record<keyof Limits, { min: number; max: number }>
}
