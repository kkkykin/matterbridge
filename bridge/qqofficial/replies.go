package qqofficial

// Called with b.mu held. Duplicate dispatches can supply a previously missing
// or changed reference index without requiring the message to be relayed again.
func (b *Bridge) rememberReference(key messageKey, record *messageRecord, ref string) {
	if !isRef(ref) {
		return
	}
	if record != nil {
		record.ref = ref
	}
	b.refs.Add(messageKey{key.group, ref}, key.id)
}

// Called with b.mu held. Records and indexes have independent LRU recency:
// a passive reply can keep a record alive after its index has been evicted.
func (b *Bridge) parentMessage(group, ref string) (id, lookup string) {
	if !isRef(ref) {
		return ref, "missing"
	}
	if parent, ok := b.refs.Get(messageKey{group, ref}); ok {
		return parent, "index"
	}
	for _, key := range b.records.Keys() {
		if key.group != group {
			continue
		}
		if record, ok := b.records.Peek(key); ok && record.ref == ref {
			b.refs.Add(messageKey{group, ref}, key.id)
			return key.id, "record"
		}
	}
	return ref, "missing"
}
