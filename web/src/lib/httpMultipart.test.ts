import { describe, expect, it } from 'vitest'
import { buildMultipartFields, fileToBase64, type MultipartFieldRow } from './httpMultipart'

const row = (overrides: Partial<MultipartFieldRow> = {}): MultipartFieldRow => ({
  name: '', value: '', isFile: false, fileName: '', contentType: '', base64: '', ...overrides,
})

describe('buildMultipartFields', () => {
  it('builds text and file fields in order and skips blank rows', () => {
    const result = buildMultipartFields([
      row(),
      row({ name: ' title ', value: 'hello' }),
      row({ name: 'avatar', isFile: true, fileName: 'pic.png', contentType: ' image/png ', base64: 'iVBORw0KGgo=' }),
      row({ name: 'note', isFile: true, fileName: 'a.txt', base64: '' }),
    ])
    expect(result).toEqual({
      ok: true,
      fields: [
        { name: 'title', value: 'hello' },
        { name: 'avatar', fileName: 'pic.png', contentType: 'image/png', base64: 'iVBORw0KGgo=' },
        { name: 'note', fileName: 'a.txt', base64: '' },
      ],
    })
  })

  it('requires a name for non-empty rows and a selected file for file rows', () => {
    expect(buildMultipartFields([row({ value: 'orphan' })])).toEqual({
      ok: false, error: 'multipart field 1: name is required',
    })
    expect(buildMultipartFields([row({ isFile: true, fileName: 'a.bin', base64: 'AA==' })])).toEqual({
      ok: false, error: 'multipart field 1: name is required',
    })
    expect(buildMultipartFields([row({ name: 'avatar', isFile: true })])).toEqual({
      ok: false, error: 'multipart field 1: no file selected',
    })
    expect(buildMultipartFields([row(), row({ name: '  ' })])).toEqual({
      ok: false, error: 'multipart form has no fields',
    })
  })
})

describe('fileToBase64', () => {
  it('encodes raw file bytes without UTF-8 corruption', async () => {
    const file = new File([new Uint8Array([0x00, 0xff, 0xfe])], 'raw.bin')
    await expect(fileToBase64(file)).resolves.toBe('AP/+')
  })
})
