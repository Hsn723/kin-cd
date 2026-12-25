//go:generate mockgen -source=$GOFILE -package=mock_$GOPACKAGE -destination=../../mock/$GOPACKAGE/$GOFILE
package client

import (
	"encoding/json"
	"fmt"
	"maps"
	"strconv"

	"github.com/kintone-labs/go-kintone"
)

type IKintoneClient interface {
	GetAppRecords(app *kintone.App, query string) ([]*kintone.Record, int, error)
	GetRawRecord(record *kintone.Record) ([]byte, error)
}

type KintoneClient struct{}

func (c *KintoneClient) GetAppRecords(app *kintone.App, query string) ([]*kintone.Record, int, error) {
	var records []*kintone.Record
	var err error

	if query == "" {
		records, err = app.GetAllRecords(nil)
		return records, len(records), err
	}
	for {
		extendedQuery := query + " limit 100"
		if len(records) > 0 {
			extendedQuery = fmt.Sprintf("%s limit 100 offset %d", query, len(records))
		}
		batch, err := app.GetRecords(nil, extendedQuery)
		if err != nil {
			return nil, 0, err
		}
		records = append(records, batch...)
		if len(batch) < 100 {
			break
		}
	}
	return records, len(records), nil
}

func (c *KintoneClient) GetRawRecord(record *kintone.Record) ([]byte, error) {
	fields := maps.Clone(record.Fields)
	fields["$id"] = map[string]any{"type": kintone.FT_ID, "value": strconv.FormatUint(record.Id(), 10)}
	return json.Marshal(fields)
}
