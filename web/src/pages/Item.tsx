import { useEffect, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { api, filesRoute, V1 } from '../lib/api'
import { Empty, Loading } from '../components/ui'

interface Item { space: string; path: string; name: string; is_dir: boolean }

/** /file/:id and /folder/:id — the address another Pocket app keeps for a
 *  file or folder: open it where it is now. */
export default function ItemPage() {
  const { id = '' } = useParams()
  const navigate = useNavigate()
  const [err, setErr] = useState('')
  useEffect(() => {
    api.get<Item>(`${V1}/items/${encodeURIComponent(id)}`).then(it => {
      if (it.is_dir) navigate(filesRoute(it.space, it.path), { replace: true })
      else navigate(filesRoute(it.space, it.path.split('/').slice(0, -1).join('/') || '/') + `?open=${encodeURIComponent(it.name)}`, { replace: true })
    }).catch(e => setErr((e as Error).message || 'This file is gone, or you can no longer open it.'))
  }, [id, navigate])
  if (!err) return <Loading />
  return <div className="page"><Empty title="Can’t open this">{err} <Link to={filesRoute('home')}>Go to My files</Link></Empty></div>
}
