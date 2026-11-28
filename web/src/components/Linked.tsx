import { useEffect, useState } from 'react'
import { api, qs, V1 } from '../lib/api'
import { LinkedFrom } from '../pocket-ui/LinkedFrom'

/** What in your other Pocket apps links to this file or folder. A file only
 *  has an address once something asked for it (Core's picker, "Copy link"),
 *  so nothing shows — and nothing is made — until then. */
export function ItemLinkedFrom({ space, path, kind, className = '' }: { space: string; path: string; kind: 'file' | 'folder'; className?: string }) {
  const [id, setId] = useState(0)
  useEffect(() => {
    let live = true
    setId(0)
    api.get<{ id: number }>(`${V1}/items${qs({ space, path })}`).then(r => { if (live) setId(r?.id || 0) }).catch(() => {})
    return () => { live = false }
  }, [space, path])
  if (!id) return null
  return <LinkedFrom kind={kind} id={id} className={className} />
}

/** The web address of a file or folder that other Pocket apps understand
 *  (https://files…/file/12), made on first ask. */
export async function itemLink(space: string, path: string): Promise<string> {
  const it = await api.post<{ url: string }>(`${V1}/items`, { space, path })
  return location.origin + it.url
}
