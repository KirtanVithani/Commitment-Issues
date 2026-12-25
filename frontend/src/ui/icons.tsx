import type { ReactNode } from 'react'

const PATHS = {
  merge: <><circle cx="6" cy="5" r="2.2" /><circle cx="6" cy="19" r="2.2" /><circle cx="18" cy="14" r="2.2" /><path d="M6 7.2v9.6M6 7.5c0 4.5 4 6.5 9.7 6.5" /></>,
  branch: <><circle cx="6" cy="5" r="2.2" /><circle cx="6" cy="19" r="2.2" /><circle cx="18" cy="7" r="2.2" /><path d="M6 7.2v9.6M18 9.2c0 4.3-6 3.8-9.9 6" /></>,
  preview: <><path d="M2.5 12S6 5.5 12 5.5 21.5 12 21.5 12 18 18.5 12 18.5 2.5 12 2.5 12Z" /><circle cx="12" cy="12" r="2.8" /></>,
  activity: <path d="M3 12h4l3-8 4 16 3-8h4" />,
  refresh: <path d="M20 5v5h-5M4 19v-5h5M19.2 10A7.5 7.5 0 0 0 6 7.2M4.8 14A7.5 7.5 0 0 0 18 16.8" />,
  sun: <><circle cx="12" cy="12" r="4" /><path d="M12 2.5v2M12 19.5v2M2.5 12h2M19.5 12h2M5.3 5.3l1.4 1.4M17.3 17.3l1.4 1.4M5.3 18.7l1.4-1.4M17.3 6.7l1.4-1.4" /></>,
  moon: <path d="M20 14.5A8.5 8.5 0 0 1 9.5 4a8.5 8.5 0 1 0 10.5 10.5Z" />,
  chip: <><rect x="6" y="6" width="12" height="12" rx="2" /><path d="M10 2.5V6M14 2.5V6M10 18v3.5M14 18v3.5M2.5 10H6M2.5 14H6M18 10h3.5M18 14h3.5" /></>,
  key: <><circle cx="8" cy="15.5" r="4" /><path d="M11 12.5 20 3.5M16 7.5l3 3" /></>,
  spark: <path d="M12 3c.8 5 3.2 7.8 9 9-5.8 1.2-8.2 4-9 9-.8-5-3.2-7.8-9-9 5.8-1.2 8.2-4 9-9Z" />,
  close: <path d="M6 6l12 12M18 6 6 18" />,
  check: <path d="M5 12.5 10 17.5 19.5 7" />,
  next: <path d="M5 12h14M13 6l6 6-6 6" />,
  stop: <rect x="6.5" y="6.5" width="11" height="11" rx="1.5" />,
  play: <path d="M8 5.5v13l10.5-6.5Z" />,
  pause: <path d="M8.5 6v12M15.5 6v12" />,
  search: <><circle cx="11" cy="11" r="6.5" /><path d="m16 16 4.5 4.5" /></>,
  undo: <path d="M8 4 3.5 8.5 8 13M4 8.5h10a6 6 0 0 1 0 12H9" />,
  swap: <path d="M4 8h15M15 4l4 4-4 4M20 16H5M9 12l-4 4 4 4" />,
  alert: <path d="M12 4 2.8 19.5h18.4ZM12 10v4.5M12 17v.2" />,
  both: <path d="M4 6c7 0 7 6 14 6M4 18c7 0 7-6 14-6h2.5" />,
  file: <path d="M6 3h8l4.5 4.5V21H6ZM13.5 3v5h5" />,
  pencil: <path d="M4 20l1-4.5L16.5 4 20 7.5 8.5 19Z" />,
  fit: <path d="M4 9V4h5M20 9V4h-5M4 15v5h5M20 15v5h-5" />,
  chevron: <path d="m9 6 6 6-6 6" />,
} satisfies Record<string, ReactNode>

export type IconName = keyof typeof PATHS

export function Icon({ name, size = 18 }: { name: IconName; size?: number }) {
  return (
    <svg className={`icon icon-${name}`} width={size} height={size} viewBox="0 0 24 24" aria-hidden="true">
      {PATHS[name]}
    </svg>
  )
}
