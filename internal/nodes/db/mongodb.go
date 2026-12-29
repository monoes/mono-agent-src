package dbnodes

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/monoes/mono-agent/internal/workflow"
)

const mongoCloseTimeout = 5 * time.Second

func closeMongoCursor(cur *mongo.Cursor) {
	c, cancel := context.WithTimeout(context.Background(), mongoCloseTimeout)
	defer cancel()
	_ = cur.Close(c)
}

func disconnectMongoClient(client *mongo.Client) {
	c, cancel := context.WithTimeout(context.Background(), mongoCloseTimeout)
	defer cancel()
	_ = client.Disconnect(c)
}

// MongoDBNode executes MongoDB operations.
// Type: "db.mongodb"
type MongoDBNode struct{}

func (n *MongoDBNode) Type() string { return "db.mongodb" }

// PerItemConfigFields declares mongoPerItemFields (see its doc comment).
func (n *MongoDBNode) PerItemConfigFields() []string { return mongoPerItemFields }

func (n *MongoDBNode) Execute(ctx context.Context, input workflow.NodeInput, config map[string]interface{}) ([]workflow.NodeOutput, error) {
	operation, _ := config["operation"].(string)
	if operation == "" {
		operation = "find"
	}

	connStr, _ := config["connection_string"].(string)
	if connStr == "" {
		return nil, fmt.Errorf("db.mongodb: 'connection_string' is required")
	}

	database, _ := config["database"].(string)
	if database == "" {
		return nil, fmt.Errorf("db.mongodb: 'database' is required")
	}

	if isN8nMongoConfig(config) {
		return executeMongoN8n(ctx, operation, connStr, database, input, config)
	}
	config, err := resolveForItem(ctx, config, mongoPerItemFields, firstItem(input), input)
	if err != nil {
		return nil, fmt.Errorf("db.mongodb: %w", err)
	}

	collection, _ := config["collection"].(string)
	if collection == "" {
		return nil, fmt.Errorf("db.mongodb: 'collection' is required")
	}

	client, err := mongo.Connect(options.Client().ApplyURI(connStr))
	if err != nil {
		return nil, fmt.Errorf("db.mongodb: connect failed: %w", err)
	}
	defer disconnectMongoClient(client)

	coll := client.Database(database).Collection(collection)

	// Convert map[string]interface{} to bson.D
	filterMap, _ := config["filter"].(map[string]interface{})
	filter := mapToBSON(filterMap)

	updateMap, _ := config["update"].(map[string]interface{})
	update := mapToBSON(updateMap)

	limitVal := 0
	if v, ok := config["limit"].(float64); ok {
		limitVal = int(v)
	}

	switch operation {
	case "find":
		findOpts := options.Find()
		if limitVal > 0 {
			findOpts.SetLimit(int64(limitVal))
		}
		cursor, err := coll.Find(ctx, filter, findOpts)
		if err != nil {
			return nil, fmt.Errorf("db.mongodb: find failed: %w", err)
		}
		defer closeMongoCursor(cursor)

		var items []workflow.Item
		for cursor.Next(ctx) {
			var doc map[string]interface{}
			if err := cursor.Decode(&doc); err != nil {
				return nil, fmt.Errorf("db.mongodb: decode failed: %w", err)
			}
			normalizeMongoDoc(doc)
			items = append(items, workflow.NewItem(doc))
		}
		if err := cursor.Err(); err != nil {
			return nil, fmt.Errorf("db.mongodb: cursor error: %w", err)
		}
		return []workflow.NodeOutput{{Handle: "main", Items: items}}, nil

	case "insert_one":
		docMap, _ := config["document"].(map[string]interface{})
		if docMap == nil {
			return nil, fmt.Errorf("db.mongodb: 'document' is required for insert_one")
		}
		result, err := coll.InsertOne(ctx, docMap)
		if err != nil {
			return nil, fmt.Errorf("db.mongodb: insert_one failed: %w", err)
		}
		item := workflow.NewItem(map[string]interface{}{
			"inserted_id": fmt.Sprintf("%v", result.InsertedID),
		})
		return []workflow.NodeOutput{{Handle: "main", Items: []workflow.Item{item}}}, nil

	case "insert_many":
		var docs []interface{}
		if rawDocs, ok := config["document"].([]interface{}); ok {
			docs = rawDocs
		} else if docMap, ok := config["document"].(map[string]interface{}); ok {
			docs = []interface{}{docMap}
		}
		if len(docs) == 0 {
			return nil, fmt.Errorf("db.mongodb: 'document' is required for insert_many")
		}
		result, err := coll.InsertMany(ctx, docs)
		if err != nil {
			return nil, fmt.Errorf("db.mongodb: insert_many failed: %w", err)
		}
		ids := make([]interface{}, len(result.InsertedIDs))
		for i, id := range result.InsertedIDs {
			ids[i] = fmt.Sprintf("%v", id)
		}
		item := workflow.NewItem(map[string]interface{}{
			"inserted_ids":   ids,
			"inserted_count": len(ids),
		})
		return []workflow.NodeOutput{{Handle: "main", Items: []workflow.Item{item}}}, nil

	case "update_one":
		if len(filter) == 0 {
			return nil, fmt.Errorf("db.mongodb: 'filter' is required for update_one (refusing to match all documents)")
		}
		result, err := coll.UpdateOne(ctx, filter, update)
		if err != nil {
			return nil, fmt.Errorf("db.mongodb: update_one failed: %w", err)
		}
		item := workflow.NewItem(map[string]interface{}{
			"matched_count":  result.MatchedCount,
			"modified_count": result.ModifiedCount,
			"upserted_count": result.UpsertedCount,
		})
		return []workflow.NodeOutput{{Handle: "main", Items: []workflow.Item{item}}}, nil

	case "update_many":
		if len(filter) == 0 {
			return nil, fmt.Errorf("db.mongodb: 'filter' is required for update_many (refusing to match all documents)")
		}
		result, err := coll.UpdateMany(ctx, filter, update)
		if err != nil {
			return nil, fmt.Errorf("db.mongodb: update_many failed: %w", err)
		}
		item := workflow.NewItem(map[string]interface{}{
			"matched_count":  result.MatchedCount,
			"modified_count": result.ModifiedCount,
			"upserted_count": result.UpsertedCount,
		})
		return []workflow.NodeOutput{{Handle: "main", Items: []workflow.Item{item}}}, nil

	case "delete_one":
		if len(filter) == 0 {
			return nil, fmt.Errorf("db.mongodb: 'filter' is required for delete_one (refusing to match all documents)")
		}
		result, err := coll.DeleteOne(ctx, filter)
		if err != nil {
			return nil, fmt.Errorf("db.mongodb: delete_one failed: %w", err)
		}
		item := workflow.NewItem(map[string]interface{}{
			"deleted_count": result.DeletedCount,
		})
		return []workflow.NodeOutput{{Handle: "main", Items: []workflow.Item{item}}}, nil

	case "delete_many":
		if len(filter) == 0 {
			return nil, fmt.Errorf("db.mongodb: 'filter' is required for delete_many (refusing to match all documents)")
		}
		result, err := coll.DeleteMany(ctx, filter)
		if err != nil {
			return nil, fmt.Errorf("db.mongodb: delete_many failed: %w", err)
		}
		item := workflow.NewItem(map[string]interface{}{
			"deleted_count": result.DeletedCount,
		})
		return []workflow.NodeOutput{{Handle: "main", Items: []workflow.Item{item}}}, nil

	case "aggregate":
		rawPipeline, _ := config["pipeline"].([]interface{})
		pipeline := make(bson.A, len(rawPipeline))
		for i, stage := range rawPipeline {
			if m, ok := stage.(map[string]interface{}); ok {
				pipeline[i] = mapToBSON(m)
			} else {
				pipeline[i] = stage
			}
		}
		cursor, err := coll.Aggregate(ctx, pipeline)
		if err != nil {
			return nil, fmt.Errorf("db.mongodb: aggregate failed: %w", err)
		}
		defer closeMongoCursor(cursor)

		var items []workflow.Item
		for cursor.Next(ctx) {
			var doc map[string]interface{}
			if err := cursor.Decode(&doc); err != nil {
				return nil, fmt.Errorf("db.mongodb: decode failed: %w", err)
			}
			normalizeMongoDoc(doc)
			items = append(items, workflow.NewItem(doc))
		}
		if err := cursor.Err(); err != nil {
			return nil, fmt.Errorf("db.mongodb: cursor error: %w", err)
		}
		return []workflow.NodeOutput{{Handle: "main", Items: items}}, nil

	default:
		return nil, fmt.Errorf("db.mongodb: unknown operation %q", operation)
	}
}

// mapToBSON converts a map[string]interface{} to bson.D.
func mapToBSON(m map[string]interface{}) bson.D {
	if m == nil {
		return bson.D{}
	}
	d := make(bson.D, 0, len(m))
	for k, v := range m {
		d = append(d, bson.E{Key: k, Value: v})
	}
	return d
}

// normalizeMongoDoc converts bson-specific types (like ObjectID, bson.D, bson.A)
// to plain JSON-serializable values.
func normalizeMongoDoc(doc map[string]interface{}) {
	for k, v := range doc {
		doc[k] = normalizeMongoVal(v)
	}
}

func normalizeMongoVal(v interface{}) interface{} {
	switch val := v.(type) {
	case bson.ObjectID:
		return val.Hex()
	case map[string]interface{}:
		normalizeMongoDoc(val)
		return val
	case bson.D:
		m := make(map[string]interface{}, len(val))
		for _, e := range val {
			m[e.Key] = normalizeMongoVal(e.Value)
		}
		return m
	case bson.A:
		out := make([]interface{}, len(val))
		for i, el := range val {
			out[i] = normalizeMongoVal(el)
		}
		return out
	case []interface{}:
		for i, el := range val {
			val[i] = normalizeMongoVal(el)
		}
		return val
	default:
		return v
	}
}
