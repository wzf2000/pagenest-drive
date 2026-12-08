package entitysource

import "errors"

// ExtraFiles[0] in a directly executed tool is descriptor 3 in the child.
// This is never a stored entity source or a URL supplied by a user.
const GuardedMediaDescriptorPath = "/proc/self/fd/3"

var ErrGuardedMediaInput = errors.New("guarded local media input unavailable")
