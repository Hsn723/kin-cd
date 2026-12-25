package v1

type WidgetSpec struct {
	RecordID int64  `json:"record_id" kinon:"$id,type=__ID__"`
	Name     string `json:"name" kinon:"name"`
	Count    int64  `json:"count" kinon:"count"`
}
