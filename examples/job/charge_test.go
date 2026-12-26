package job

import (
	"testing"

	"github.com/endritv/onceproof/laravelgo"
	laravel "go.laravel.com"
	"go.laravel.com/laraveltest"
)

func newClient(t testing.TB, with ...laraveltest.Option) *laraveltest.Client {
	with = append(with, laraveltest.Env(map[string]string{"DATABASE_URL": ""}))
	return laraveltest.New(t, laravel.Options{Jobs: []any{Charge{}}}, with...)
}

func TestChargeSurvivesACrash(t *testing.T) {
	laravelgo.Job(t, newClient, func(*laravelgo.App) any {
		return Charge{OrderID: "order_1", Cents: 4900}
	})
}
