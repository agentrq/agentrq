// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The desktop webview shows nothing when a download ends: the toast that says
 * where the file went, and the link that reveals it by the shell's own id.
 */

import { describe, it, expect, vi, beforeEach } from 'vitest'
import { SAVED_DURATION, fileName, watchDesktopDownloads } from '../src/desktop/useDesktopDownloads'

let finished
let downloads
let toasts

beforeEach(() => {
  finished = null
  downloads = {
    onFinished: vi.fn((cb) => { finished = cb; return () => { finished = null } }),
    reveal: vi.fn(() => Promise.resolve(true)),
  }
  toasts = { addToast: vi.fn(), notifyError: vi.fn() }
})

describe('fileName', () => {
  it('takes the last part of a path, with either separator', () => {
    expect(fileName('/home/me/Downloads/report.pdf')).toBe('report.pdf')
    expect(fileName('C:\\Users\\me\\Downloads\\report (1).pdf')).toBe('report (1).pdf')
    expect(fileName('/tmp/dir/')).toBe('dir')
  })

  it('is empty for no path', () => {
    expect(fileName('')).toBe('')
    expect(fileName(undefined)).toBe('')
    expect(fileName('/')).toBe('')
  })
})

describe('watchDesktopDownloads', () => {
  it('does nothing without the bridge, and still hands back an unsubscribe', () => {
    expect(watchDesktopDownloads(undefined, toasts)()).toBeUndefined()
    expect(watchDesktopDownloads({}, toasts)()).toBeUndefined()
    expect(toasts.addToast).not.toHaveBeenCalled()
  })

  it('subscribes once, and unsubscribes with what it hands back', () => {
    const stop = watchDesktopDownloads(downloads, toasts)
    expect(downloads.onFinished).toHaveBeenCalledTimes(1)
    stop()
    expect(finished).toBeNull()
  })

  it('says where a saved file went, and reveals it by its id', async () => {
    watchDesktopDownloads(downloads, toasts)
    finished({ id: 'd1', path: '/home/me/Downloads/report.pdf', ok: true })

    expect(toasts.addToast).toHaveBeenCalledWith(
      '/home/me/Downloads/report.pdf', 'success', 'Downloaded report.pdf', SAVED_DURATION,
      { label: 'Show in folder', run: expect.any(Function) },
    )
    await toasts.addToast.mock.calls[0][4].run()
    expect(downloads.reveal).toHaveBeenCalledWith('d1')
    expect(toasts.notifyError).not.toHaveBeenCalled()
  })

  it('says so when the file is no longer there to reveal', async () => {
    watchDesktopDownloads(downloads, toasts)
    finished({ id: 'd1', path: 'C:\\Users\\me\\Downloads\\a.csv', ok: true })
    const { run } = toasts.addToast.mock.calls[0][4]

    downloads.reveal.mockResolvedValueOnce(false)
    await run()
    downloads.reveal.mockRejectedValueOnce(new Error('gone'))
    await run()

    expect(toasts.notifyError.mock.calls).toEqual([
      ['a.csv has been moved or deleted.', 'Could not show it'],
      ['a.csv has been moved or deleted.', 'Could not show it'],
    ])
  })

  it('says a download finished even when the webview gave no path', () => {
    watchDesktopDownloads(downloads, toasts)
    finished({ id: 'd2', path: '', ok: true })
    expect(toasts.addToast).toHaveBeenCalledWith('The download finished.', 'success', 'Downloaded')
  })

  it('says a download failed, naming the file when it can', () => {
    watchDesktopDownloads(downloads, toasts)
    finished({ id: 'd3', path: '/home/me/Downloads/big.zip', ok: false })
    finished({ id: 'd4', path: '', ok: false })
    expect(toasts.notifyError.mock.calls).toEqual([
      ['Could not save big.zip.', 'Download failed'],
      ['The download did not finish.', 'Download failed'],
    ])
    expect(toasts.addToast).not.toHaveBeenCalled()
  })
})
