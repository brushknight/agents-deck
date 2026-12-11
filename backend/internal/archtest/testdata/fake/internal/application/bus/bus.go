// An application package with one allowed import and one banned one.
package bus

import (
	"net/http"

	"example.com/fake/internal/domain/agent"
)

var _ = http.MethodGet
var _ = agent.Sessions
