import { z } from 'zod'
import { PerformanceService as PerformanceBinding } from '../../bindings/github.com/wensboy/lightpc/backend/service/performance'
import { Group } from '../../bindings/github.com/wensboy/lightpc/backend/domain/service/performance/models'

// groupSchema mirrors the four resource groups this build collects.
const groupSchema = z.enum(['cpu', 'mem', 'disk', 'net'])

// metricSchema validates one reading. Value stays unknown because a group reports what it measured: the name is what
// tells the interface how to format it, and a schema that guessed a shape would reject a reading the engine can produce.
const metricSchema = z.object({
  id: z.number(),
  group: groupSchema,
  name: z.string(),
  value: z.unknown(),
  timestamp: z.number().default(0),
})

const groupsSchema = z.object({
  groups: z.array(groupSchema).default([]),
})

const snapshotSchema = z.object({
  group: groupSchema,
  // Milliseconds. The reader sets its timer with it, so the panel never polls faster than the loop samples.
  interval: z.number().default(0),
  items: z.array(metricSchema).default([]),
})

/** PerformanceGroup is the resource a metric belongs to. */
export type PerformanceGroup = z.infer<typeof groupSchema>

/** PerformanceMetric is one reading. */
export type PerformanceMetric = z.infer<typeof metricSchema>

/** PerformanceSnapshot is the answer of one read. */
export type PerformanceSnapshot = z.infer<typeof snapshotSchema>

// historySchema validates a window read: one entry per sampling tick, oldest first.
const historySchema = z.object({
  group: groupSchema,
  interval: z.number().default(0),
  turns: z.array(z.array(metricSchema)).default([]),
})

/** PerformanceHistory is the answer of one window read. */
export type PerformanceHistory = z.infer<typeof historySchema>

// groupMembers maps the string union this contract speaks onto the enum the binding declares.
//
// The generator turns a Go `type Group string` with constants into a TypeScript enum, whose members are not assignable
// from bare strings. Keeping the mapping here means a caller keeps working with plain values and only this file, the one
// place that already knows about the binding, deals with its shape.
const groupMembers: Record<PerformanceGroup, Group> = {
  cpu: Group.GroupCPU,
  mem: Group.GroupMem,
  disk: Group.GroupDisk,
  net: Group.GroupNet,
}

/** PerformanceService is the contract the performance panel depends on. */
export interface PerformanceService {
  /** groups lists what has a collector, so the switcher cannot offer a view that is always empty. */
  groups(): Promise<PerformanceGroup[]>
  /** snapshot returns the newest reading of one group. */
  snapshot(group: PerformanceGroup): Promise<PerformanceSnapshot>
  /** history returns what the group's window still holds, one entry per sampling tick, oldest first. */
  history(group: PerformanceGroup): Promise<PerformanceHistory>
}

// performanceService talks to the backend. Nothing is cached: a metric is only meaningful as its newest value, so every
// call goes to the engine that keeps it.
export const performanceService: PerformanceService = {
  async groups() {
    const parsed = groupsSchema.safeParse(await PerformanceBinding.Groups())
    if (!parsed.success) {
      throw new Error(`performance groups rejected: ${parsed.error.message}`)
    }
    return parsed.data.groups
  },

  async snapshot(group) {
    const parsed = snapshotSchema.safeParse(await PerformanceBinding.Snapshot({ group: groupMembers[group] }))
    if (!parsed.success) {
      throw new Error(`performance snapshot rejected: ${parsed.error.message}`)
    }
    return parsed.data
  },

  async history(group) {
    const parsed = historySchema.safeParse(await PerformanceBinding.History({ group: groupMembers[group] }))
    if (!parsed.success) {
      throw new Error(`performance history rejected: ${parsed.error.message}`)
    }
    return parsed.data
  },
}
