package serial

import "github.com/brushknight/agents-deck/backend/internal/application/ports/out/serialports"

func list() ([]serialports.Info, error) { return listSysfs("/sys") }
