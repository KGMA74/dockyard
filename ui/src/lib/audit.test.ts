import { describe, expect, it } from 'vitest'
import type { AuditEntry } from '@/api'
import { auditTarget } from './audit'

const entry = (action: string, more: Partial<AuditEntry> = {}): AuditEntry => ({ id: 1, at: '', actor: 'root', action, result: '201', ...more })

describe('auditTarget', () => {
  it('names the robot the server recorded, as no URL holds it', () => {
    expect(auditTarget(entry('POST /api/admin/robots', { details: 'robot+thilgate-sdk' }))).toBe('robot+thilgate-sdk')
    expect(auditTarget(entry('PUT /api/admin/robots/4', { details: 'robot+ci' }))).toBe('robot+ci')
  })

  it('keeps reading users from the path and repositories from their field', () => {
    expect(auditTarget(entry('DELETE /api/admin/users/a%40b.c'))).toBe('a@b.c')
    expect(auditTarget(entry('DELETE /api/admin/repositories', { repo: 'pkg/maven/com/example/auth' }))).toBe('com.example:auth')
    // Details of other routes are not a target (a digest, for instance).
    expect(auditTarget(entry('POST /api/admin/gc', { details: 'sha256:abc' }))).toBe('')
  })
})
