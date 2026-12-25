export interface Line {
  text: string
  /** True when the line differs from the version it is compared with. */
  changed: boolean
}

const MAX_CELLS = 400_000

/** Marks the lines of `after` that are not part of its longest common subsequence with `before`. */
export function markChanges(before: string, after: string): Line[] {
  const next = after === '' ? [] : after.split('\n')
  const previous = before === '' ? [] : before.split('\n')
  let start = 0
  while (start < next.length && start < previous.length && next[start] === previous[start]) start++
  let endNext = next.length
  let endPrevious = previous.length
  while (endNext > start && endPrevious > start && next[endNext - 1] === previous[endPrevious - 1]) {
    endNext--
    endPrevious--
  }
  const changed = new Uint8Array(next.length).fill(1, start, endNext)
  const rows = endPrevious - start
  const columns = endNext - start
  if (rows > 0 && columns > 0 && rows * columns <= MAX_CELLS) {
    const width = columns + 1
    const lengths = new Uint32Array((rows + 1) * width)
    for (let i = rows - 1; i >= 0; i--)
      for (let j = columns - 1; j >= 0; j--)
        lengths[i * width + j] =
          previous[start + i] === next[start + j]
            ? lengths[(i + 1) * width + j + 1] + 1
            : Math.max(lengths[(i + 1) * width + j], lengths[i * width + j + 1])
    for (let i = 0, j = 0; i < rows && j < columns; ) {
      if (previous[start + i] === next[start + j]) {
        changed[start + j] = 0
        i++
        j++
      } else if (lengths[(i + 1) * width + j] >= lengths[i * width + j + 1]) i++
      else j++
    }
  }
  return next.map((text, i) => ({ text, changed: changed[i] === 1 }))
}
