package qqofficial

// Called with b.mu held. Duplicate dispatches can supply a previously missing
// or changed reference index without requiring the message to be relayed again.
func (b *Bridge) rememberReference(key messageKey, record *messageRecord, ref string) {
	if !isRef(ref) {
		return
	}
	previous := ""
	if record != nil {
		previous = record.ref
		record.ref = ref
	}
	b.refs.Add(messageKey{key.group, ref}, key.id)
	if record == nil || previous != ref {
		b.Log.WithField("group_openid", key.group).WithField("message_id", key.id).
			WithField("previous_reference_index", previous).WithField("message_reference_index", ref).
			WithField("reference_cache_entries", b.refs.Len()).
			Debug("QQ official reference index updated")
	}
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
