package broken

import (
	"testing"

	"github.com/endritv/onceproof/examples/shop"
	"github.com/endritv/onceproof/laravelgo"
)

func TestCheckoutSurvivesACrash(t *testing.T) {
	laravelgo.Workflow(t, shop.NewClient(Checkout{}), func(app *laravelgo.App) any {
		order, err := shop.CreateOrder(app.Context())
		if err != nil {
			t.Fatal(err)
		}

		return Checkout{OrderID: order.ID}
	})
}
