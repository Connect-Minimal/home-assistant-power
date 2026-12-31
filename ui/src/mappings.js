export function choices(switches, printers, row) {
  const used = new Set(printers.filter((p) => p.id !== row.id).map((p) => p.entity));
  const items = switches
    .filter((s) => !used.has(s.id))
    .map(({ id, name }) => ({ value: id, label: name && name !== id ? name + ' · ' + id : id }))
    .sort((a, b) => a.label.localeCompare(b.label));
  // Preserve a missing assignment so it can still be removed.
  if (row.entity && !items.some((s) => s.value === row.entity)) {
    items.unshift({ value: row.entity, label: row.entity });
  }
  return items;
}
