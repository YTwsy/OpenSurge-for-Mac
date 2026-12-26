// Use the native Fetch types together so the test can parse the wire body.
import { afterEach, expect, it, vi } from 'vitest'
import { api } from './api'

afterEach(() => { vi.unstubAllGlobals() })

it('sends a complete in-memory multipart body over the desktop transport', async () => {
  vi.stubGlobal('document', { querySelector: () => ({ content: 'local-capability' }) })
  const fetcher = vi.fn(async (_path: string, _init: RequestInit) => Response.json({}))
  vi.stubGlobal('fetch', fetcher)
  const file = new File(['\uFEFFproxies: []\r\n# 香港 ', 'a'.repeat(70000)], '本地配置.yaml', { type: 'text/yaml' })

  await api.importFile(file)

  expect(fetcher).toHaveBeenCalledOnce()
  const [path, init] = fetcher.mock.calls[0]
  expect(path).toBe('/api/v1/sources')
  expect(init.method).toBe('POST')
  expect(init.body).toBeInstanceOf(ArrayBuffer)
  const request = new Request('https://localhost' + path, init)
  expect(request.headers.get('X-OpenSurge-Desktop')).toBe('local-capability')
  expect(request.headers.get('Content-Type')).toMatch(/^multipart\/form-data; boundary=/)
  const form = await request.formData()
  expect(form.get('name')).toBe(file.name)
  expect(form.get('kind')).toBe('mihomo_profile')
  const uploaded = form.get('file') as File
  expect(uploaded.name).toBe(file.name)
  expect(await uploaded.arrayBuffer()).toEqual(await file.arrayBuffer())
})

it('rejects oversized desktop imports before buffering or posting', async () => {
  vi.stubGlobal('document', { querySelector: () => ({ content: 'local-capability' }) })
  const fetcher = vi.fn()
  vi.stubGlobal('fetch', fetcher)
  await expect(api.importFile(new File([new Uint8Array((10 << 20) + 1)], 'big.yml'))).rejects.toThrow('10 MiB')
  expect(fetcher).not.toHaveBeenCalled()
})
