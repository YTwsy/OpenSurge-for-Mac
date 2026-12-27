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

it('preserves a file at the exact desktop limit including its last byte', async () => {
  vi.stubGlobal('document', { querySelector: () => ({ content: 'local-capability' }) })
  const bytes = new Uint8Array(10 << 20)
  bytes[0] = 35
  bytes[bytes.length - 1] = 10
  const file = new File([bytes], 'limit.yml', { type: 'application/yaml' })
  const read = vi.spyOn(file, 'arrayBuffer')
  const fetcher = vi.fn(async (_path: string, init: RequestInit) => {
    const form = await new Request('https://localhost', init).formData()
    const upload = form.get('file') as File
    expect(upload.name).toBe(file.name)
    expect(upload.type).toBe(file.type)
    expect(upload.size).toBe(file.size)
    expect(new Uint8Array(await upload.arrayBuffer()).every((byte, index) => byte === bytes[index])).toBe(true)
    return Response.json({})
  })
  vi.stubGlobal('fetch', fetcher)
  await api.importFile(file)
  expect(read).toHaveBeenCalledOnce()
  expect(fetcher).toHaveBeenCalledOnce()
})

it('keeps browser uploads as native FormData without setting the boundary', async () => {
  vi.stubGlobal('document', { querySelector: () => null })
  const file = new File(['rules: []'], 'browser.yaml')
  const read = vi.spyOn(file, 'arrayBuffer')
  const fetcher = vi.fn(async (_path: string, _init: RequestInit) => Response.json({}))
  vi.stubGlobal('fetch', fetcher)
  await api.importFile(file)
  const [, init] = fetcher.mock.calls[0]
  expect((init.body as FormData).get('file')).toBe(file)
  expect(new Headers(init.headers).has('Content-Type')).toBe(false)
  expect(read).not.toHaveBeenCalled()
})

it.each([null, 'multipart/form-data', 'multipart/form-data; boundary=', 'text/plain'])('rejects invalid desktop form type %s without posting', async contentType => {
  vi.stubGlobal('document', { querySelector: () => ({ content: 'local-capability' }) })
  vi.stubGlobal('Response', class extends Response {
    constructor(data: FormData) {
      super(data)
      if (contentType === null) this.headers.delete('Content-Type')
      else this.headers.set('Content-Type', contentType)
    }
  })
  const fetcher = vi.fn()
  vi.stubGlobal('fetch', fetcher)
  await expect(api.importFile(new File(['rules: []'], 'test.yml'))).rejects.toThrow('上传请求')
  expect(fetcher).not.toHaveBeenCalled()
})

it('never posts a short disk read or truncated serialized body', async () => {
  vi.stubGlobal('document', { querySelector: () => ({ content: 'local-capability' }) })
  const fetcher = vi.fn()
  vi.stubGlobal('fetch', fetcher)
  const file = new File(['rules: []'], 'test.yml')
  vi.spyOn(file, 'arrayBuffer').mockResolvedValueOnce(new ArrayBuffer(1))
  await expect(api.importFile(file)).rejects.toThrow('读取不完整')
  vi.stubGlobal('Response', class extends Response {
    async arrayBuffer() { return new ArrayBuffer(0) }
  })
  await expect(api.importFile(file)).rejects.toThrow('上传请求')
  expect(fetcher).not.toHaveBeenCalled()
})
