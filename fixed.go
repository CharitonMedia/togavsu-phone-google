package phonegoogle

// Fixed numbers, named and composed as Matter Clock does so modulekit.CheckSource
// (settings.CheckModule / AC-030) can tell a fixed rule from a firm tunable. A value a
// firm might change is a module setting in package/togavsu-module.yaml, never one of these.
const (
	zero  = int(0)
	one   = zero + 1
	two   = one + one
	three = two + one
	four  = two + two
	five  = two + three
	ten   = two * five
	sixty = (five + one) * ten
	// sixteen is the byte width of a diagnostic reference's random part.
	sixteen = four * four
)

const (
	// webhookSkewSeconds: an event's timestamp must be within five minutes of the
	// module's clock.
	webhookSkewSeconds = five * sixty
	// contractIdempotencyDays: the same request_id returns the same result for at least
	// seven days (docs/contracts/README.md).
	contractIdempotencyDays = five + two
	// maxEventBytes: largest core or Google push body this module reads (1 MiB).
	maxEventBytes = one << (ten + ten)
	// maxContractBodyBytes: largest contract request body read locally (16 MiB).
	maxContractBodyBytes = one << (ten + ten + four)
)
