package plugins

import (
	"github.com/gdubicki/dynamotd/dynamotd"
)

func init() {
	dynamotd.Register(timestampLabel, dynamotd.NoSettings{}, dynamotd.SingleRow(Timestamp), "timestamp")
}

const timestampLabel = "Information as of"

func Timestamp(dynamotd.NoSettings) dynamotd.Row {
	return dynamotd.Row{
		Label: dynamotd.SingleColorLabel(timestampLabel),
		Value: dynamotd.SingleColorValue(dynamotd.FormatSeconds(now())),
	}
}
