import { noticeService } from '@/services/notice'

/**
 * reportError raises a failed call as a notice.
 *
 * A rejection from a service is not something a single panel can render: it belongs to whoever acted, and they may be
 * looking at a form whose fields say nothing about a database. The notice centre is the one place that outlives the call
 * and shows the message wherever the person has navigated since.
 *
 * The send itself never rejects: a failure to report a failure would replace the useful message with a useless one.
 */
export function reportError(cause: unknown, title: string, source: string): void {
  const content = cause instanceof Error ? cause.message : String(cause)
  void noticeService
    .send({ level: 'error', title, content: content || title, source })
    .catch(() => undefined)
}
