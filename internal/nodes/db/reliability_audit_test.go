package dbnodes

import (
	"reflect"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestBuildPostgresAndMySQLQuery_DeterministicColumnOrder(t *testing.T) {
	data := map[string]interface{}{"z_col": 3, "a_col": 1, "m_col": 2}
	for i := 0; i < 20; i++ {
		q, params, err := buildPostgresQuery("insert", "items", data, nil, map[string]interface{}{})
		if err != nil {
			t.Fatalf("buildPostgresQuery error: %v", err)
		}
		wantQ := `INSERT INTO "items" ("a_col", "m_col", "z_col") VALUES ($1, $2, $3)`
		if q != wantQ || !reflect.DeepEqual(params, []interface{}{1, 2, 3}) {
			t.Fatalf("iter %d: got (%q, %v), want (%q, [1 2 3])", i, q, params, wantQ)
		}

		mq, mparams, err := buildMySQLQuery("insert", "items", data, nil, map[string]interface{}{})
		if err != nil {
			t.Fatalf("buildMySQLQuery error: %v", err)
		}
		wantMQ := "INSERT INTO `items` (`a_col`, `m_col`, `z_col`) VALUES (?, ?, ?)"
		if mq != wantMQ || !reflect.DeepEqual(mparams, []interface{}{1, 2, 3}) {
			t.Fatalf("iter %d: got (%q, %v), want (%q, [1 2 3])", i, mq, mparams, wantMQ)
		}
	}
}

func TestNormalizeMongoDoc_HandlesNestedBsonDAndA(t *testing.T) {
	oid := bson.NewObjectID()
	doc := map[string]interface{}{
		"_id": oid,
		"nested": bson.D{
			{Key: "ref", Value: oid},
			{Key: "arr", Value: bson.A{oid, "ok"}},
		},
	}
	normalizeMongoDoc(doc)
	if doc["_id"] != oid.Hex() {
		t.Fatalf("_id = %v, want %s", doc["_id"], oid.Hex())
	}
	nested, ok := doc["nested"].(map[string]interface{})
	if !ok {
		t.Fatalf("nested type = %T, want map[string]interface{}", doc["nested"])
	}
	if nested["ref"] != oid.Hex() {
		t.Fatalf("nested.ref = %v, want %s", nested["ref"], oid.Hex())
	}
	arr, ok := nested["arr"].([]interface{})
	if !ok || len(arr) != 2 || arr[0] != oid.Hex() || arr[1] != "ok" {
		t.Fatalf("nested.arr = %#v, want [%s ok]", nested["arr"], oid.Hex())
	}
}
