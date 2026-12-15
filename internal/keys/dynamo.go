package keys

import (
	"context"
	"errors"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

// dynamoAPI is the part of the DynamoDB client the store uses; tests fake it.
type dynamoAPI interface {
	GetItem(context.Context, *dynamodb.GetItemInput, ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error)
	PutItem(context.Context, *dynamodb.PutItemInput, ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error)
	Scan(context.Context, *dynamodb.ScanInput, ...func(*dynamodb.Options)) (*dynamodb.ScanOutput, error)
	Query(context.Context, *dynamodb.QueryInput, ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error)
	UpdateItem(context.Context, *dynamodb.UpdateItemInput, ...func(*dynamodb.Options)) (*dynamodb.UpdateItemOutput, error)
}

// Dynamo is the key store in the DynamoDB table created by infra/keys.tf.
type Dynamo struct {
	Client dynamoAPI
	Table  string
}

func (d *Dynamo) Get(ctx context.Context, hash string) (*Record, error) {
	out, err := d.Client.GetItem(ctx, &dynamodb.GetItemInput{
		TableName:      aws.String(d.Table),
		Key:            map[string]types.AttributeValue{"key_hash": &types.AttributeValueMemberS{Value: hash}},
		ConsistentRead: aws.Bool(true),
	})
	if err != nil {
		return nil, err
	}
	if out.Item == nil {
		return nil, ErrNotFound
	}
	return fromItem(out.Item), nil
}

func (d *Dynamo) Put(ctx context.Context, r *Record) error {
	_, err := d.Client.PutItem(ctx, &dynamodb.PutItemInput{
		TableName: aws.String(d.Table),
		Item: map[string]types.AttributeValue{
			"key_hash":   &types.AttributeValueMemberS{Value: r.Hash},
			"key_id":     &types.AttributeValueMemberS{Value: r.ID},
			"owner":      &types.AttributeValueMemberS{Value: r.Owner},
			"created_at": &types.AttributeValueMemberS{Value: r.CreatedAt.Format(time.RFC3339)},
			"disabled":   &types.AttributeValueMemberBOOL{Value: r.Disabled},
		},
		// Never overwrite: a hash collision would mean a broken random source.
		ConditionExpression: aws.String("attribute_not_exists(key_hash)"),
	})
	return err
}

func (d *Dynamo) List(ctx context.Context) ([]Record, error) {
	var out []Record
	p := dynamodb.NewScanPaginator(d.Client, &dynamodb.ScanInput{TableName: aws.String(d.Table)})
	for p.HasMorePages() {
		page, err := p.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, it := range page.Items {
			out = append(out, *fromItem(it))
		}
	}
	return out, nil
}

func (d *Dynamo) Revoke(ctx context.Context, id string) error {
	q, err := d.Client.Query(ctx, &dynamodb.QueryInput{
		TableName:                 aws.String(d.Table),
		IndexName:                 aws.String("by-key-id"),
		KeyConditionExpression:    aws.String("key_id = :id"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":id": &types.AttributeValueMemberS{Value: id}},
	})
	if err != nil {
		return err
	}
	if len(q.Items) == 0 {
		return errors.New("no key with ID " + id)
	}
	_, err = d.Client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName:                 aws.String(d.Table),
		Key:                       map[string]types.AttributeValue{"key_hash": q.Items[0]["key_hash"]},
		UpdateExpression:          aws.String("SET disabled = :t"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":t": &types.AttributeValueMemberBOOL{Value: true}},
	})
	return err
}

func fromItem(it map[string]types.AttributeValue) *Record {
	s := func(k string) string {
		if v, ok := it[k].(*types.AttributeValueMemberS); ok {
			return v.Value
		}
		return ""
	}
	r := &Record{Hash: s("key_hash"), ID: s("key_id"), Owner: s("owner")}
	r.CreatedAt, _ = time.Parse(time.RFC3339, s("created_at"))
	if v, ok := it["disabled"].(*types.AttributeValueMemberBOOL); ok {
		r.Disabled = v.Value
	}
	return r
}
