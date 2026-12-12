package keys

import (
	"context"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

// fakeDynamo keeps items by key_hash.
type fakeDynamo struct {
	dynamoAPI
	items map[string]map[string]types.AttributeValue
}

func (f *fakeDynamo) PutItem(_ context.Context, in *dynamodb.PutItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error) {
	f.items[in.Item["key_hash"].(*types.AttributeValueMemberS).Value] = in.Item
	return &dynamodb.PutItemOutput{}, nil
}

func (f *fakeDynamo) GetItem(_ context.Context, in *dynamodb.GetItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error) {
	return &dynamodb.GetItemOutput{Item: f.items[in.Key["key_hash"].(*types.AttributeValueMemberS).Value]}, nil
}

func TestDynamoStoresHashNotKey(t *testing.T) {
	f := &fakeDynamo{items: map[string]map[string]types.AttributeValue{}}
	d := &Dynamo{Client: f, Table: "t"}
	key, r := New("rscott", time.Date(2026, 12, 12, 19, 0, 0, 0, time.UTC))
	if err := d.Put(t.Context(), r); err != nil {
		t.Fatal(err)
	}

	for name, v := range f.items[r.Hash] {
		if s, ok := v.(*types.AttributeValueMemberS); ok && s.Value == key {
			t.Errorf("the key itself was stored, as %s", name)
		}
	}
	got, err := d.Get(t.Context(), Hash(key))
	if err != nil || *got != *r {
		t.Errorf("Get = %+v, %v\nwant  %+v", got, err, r)
	}
	if _, err := d.Get(t.Context(), Hash("hmg_other")); err != ErrNotFound {
		t.Errorf("missing key: err = %v, want ErrNotFound", err)
	}
}
