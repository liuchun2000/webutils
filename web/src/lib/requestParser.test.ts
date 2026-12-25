import { describe, expect, it } from 'vitest'
import { parseRequestCommand } from './requestParser'

describe('parseRequestCommand', () => {
  it('returns null for unrecognized or empty input', () => {
    expect(parseRequestCommand('')).toBeNull()
    expect(parseRequestCommand('   ')).toBeNull()
    expect(parseRequestCommand('hello world')).toBeNull()
    expect(parseRequestCommand('fetchSomething()')).toBeNull()
  })

  describe('curl', () => {
    it('parses a simple GET with quoted headers and ignores flags without values', () => {
      expect(parseRequestCommand(
        `curl -sS -H 'Accept: application/json' 'https://example.com/api?a=1&b=2'`,
      )).toEqual({
        method: 'GET',
        url: 'https://example.com/api?a=1&b=2',
        headers: 'Accept: application/json',
        body: '',
      })
    })

    it('defaults to POST when body is present and joins multiple data segments', () => {
      expect(parseRequestCommand(
        `curl --request PUT --url 'https://example.com/items' -H "Content-Type: application/json" --data-raw '{"a":1}' --data-urlencode 'b=hello world'`,
      )).toEqual({
        method: 'PUT',
        url: 'https://example.com/items',
        headers: 'Content-Type: application/json',
        body: '{"a":1}&b=hello world',
      })
      expect(parseRequestCommand(`curl -d 'a=1' https://example.com/items`)).toEqual({
        method: 'POST',
        url: 'https://example.com/items',
        headers: '',
        body: 'a=1',
      })
    })

    it('handles line continuations, escaped quotes, curl.exe and curl-style URL parameters', () => {
      expect(parseRequestCommand(
        `curl.exe -X POST \\\n  -H "X-Token: \\"secret\\"" \\\n  https://example.com/submit`,
      )).toEqual({
        method: 'POST',
        url: 'https://example.com/submit',
        headers: 'X-Token: "secret"',
        body: '',
      })
    })

    it('returns null when no http(s) URL is present', () => {
      expect(parseRequestCommand('curl -X POST -d "a=1" example.com')).toBeNull()
    })
  })

  describe('fetch', () => {
    it('parses method, headers and string body', () => {
      expect(parseRequestCommand(
        `fetch("https://example.com/api", { method: "post", headers: { "Content-Type": "application/json", Accept: "application/json" }, body: '{"x":1}' })`,
      )).toEqual({
        method: 'POST',
        url: 'https://example.com/api',
        headers: 'Content-Type: application/json\nAccept: application/json',
        body: '{"x":1}',
      })
    })

    it('evaluates JSON.stringify body literals and keeps commas inside strings', () => {
      expect(parseRequestCommand(
        `fetch('https://example.com/api', { method: 'PATCH', body: JSON.stringify({ name: 'a,b', count: 2, ok: true, empty: null }) })`,
      )).toEqual({
        method: 'PATCH',
        url: 'https://example.com/api',
        headers: '',
        body: '{"name":"a,b","count":2,"ok":true,"empty":null}',
      })
    })

    it('defaults to GET, ignores non-literal body expressions and rejects dynamic URLs', () => {
      expect(parseRequestCommand(`fetch('https://example.com/api')`)).toEqual({
        method: 'GET',
        url: 'https://example.com/api',
        headers: '',
        body: '',
      })
      expect(parseRequestCommand(`fetch('https://example.com/api', { body: JSON.stringify(payload) })`)).toEqual({
        method: 'GET',
        url: 'https://example.com/api',
        headers: '',
        body: '',
      })
      expect(parseRequestCommand(`fetch(url, { method: 'POST' })`)).toBeNull()
    })
  })

  describe('PowerShell', () => {
    it('parses Invoke-RestMethod with variable prefix, headers hashtable and ContentType', () => {
      expect(parseRequestCommand(
        `$res = Invoke-RestMethod -Uri 'https://example.com/api' -Method Post -Headers @{ 'X-Key' = 'abc'; Accept = 'application/json' } -ContentType 'text/plain' -Body 'hello'`,
      )).toEqual({
        method: 'POST',
        url: 'https://example.com/api',
        headers: "X-Key: abc\nAccept: application/json\nContent-Type: text/plain",
        body: 'hello',
      })
    })

    it('avoids duplicating Content-Type when headers already contain it', () => {
      expect(parseRequestCommand(
        `& irm -Uri "https://example.com/api" -Headers @{ 'content-type' = 'application/json' } -ContentType 'text/plain'`,
      )).toEqual({
        method: 'GET',
        url: 'https://example.com/api',
        headers: 'content-type: application/json',
        body: '',
      })
    })

    it('supports here-string bodies and Invoke-WebRequest aliases', () => {
      expect(parseRequestCommand(
        `iwr -Url https://example.com/api -Body @'\n{"a":1}\n'@`,
      )).toEqual({
        method: 'GET',
        url: 'https://example.com/api',
        headers: '',
        body: '{"a":1}',
      })
    })

    it('returns null when -Uri / -Url is missing', () => {
      expect(parseRequestCommand('Invoke-WebRequest -Method Post -Body "x"')).toBeNull()
    })
  })
})
