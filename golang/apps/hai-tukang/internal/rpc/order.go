package rpc

import (
	"context"

	"connectrpc.com/connect"
	v1 "github.com/wargasipil/hai-tukang/gen/haitukang/v1"
	"github.com/wargasipil/hai-tukang/internal/accounts"
	"github.com/wargasipil/hai-tukang/internal/orders"
	"github.com/wargasipil/hai-tukang/internal/photos"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Orders is what the services need of orders.Service.
type Orders interface {
	Place(ctx context.Context, buyer accounts.Account, o orders.NewOrder) (orders.Order, error)
	BuyerOrders(ctx context.Context, a accounts.Account) ([]orders.Order, error)
	StoreOrders(ctx context.Context, a accounts.Account) ([]orders.Order, error)
	Get(ctx context.Context, a accounts.Account, id int64) (orders.Order, error)
	Accept(ctx context.Context, a accounts.Account, id int64, soldOut []int64) (orders.Order, error)
	Reject(ctx context.Context, a accounts.Account, id int64) (orders.Order, error)
	ConfirmChange(ctx context.Context, a accounts.Account, id int64) (orders.Order, error)
	Cancel(ctx context.Context, a accounts.Account, id int64) (orders.Order, error)
	MarkReady(ctx context.Context, a accounts.Account, id int64) (orders.Order, error)
	MarkHandedOver(ctx context.Context, a accounts.Account, id int64) (orders.Order, error)
	ConfirmReceived(ctx context.Context, a accounts.Account, id int64) (orders.Order, error)
}

type orderServer struct {
	deps     Deps
	sessions sessions
}

// one answers a call that changes or reads one order.
func one[Req any, Res any](s *orderServer, ctx context.Context, req *connect.Request[Req], id int64,
	call func(context.Context, accounts.Account, int64) (orders.Order, error), wrap func(*v1.Order) *Res) (*connect.Response[Res], error) {
	a, err := s.sessions.account(ctx, req.Header())
	if err != nil {
		return nil, err
	}
	o, err := call(ctx, a, id)
	if err != nil {
		return nil, rpcError(err)
	}
	return connect.NewResponse(wrap(orderToProto(o))), nil
}

var handovers = map[v1.Handover]orders.Handover{v1.Handover_HANDOVER_PICKUP: orders.HandoverPickup, v1.Handover_HANDOVER_DELIVERY: orders.HandoverDelivery}

func (s *orderServer) PlaceOrder(ctx context.Context, req *connect.Request[v1.PlaceOrderRequest]) (*connect.Response[v1.PlaceOrderResponse], error) {
	a, err := s.sessions.account(ctx, req.Header())
	if err != nil {
		return nil, err
	}
	in := orders.NewOrder{StoreID: req.Msg.GetStoreId(), Handover: handovers[req.Msg.GetHandover()], Address: req.Msg.GetAddress(), Note: req.Msg.GetNote()}
	for _, l := range req.Msg.GetLines() {
		in.Lines = append(in.Lines, orders.LineInput{ProductID: l.GetProductId(), Quantity: int(l.GetQuantity())})
	}
	o, err := s.deps.Orders.Place(ctx, a, in)
	if err != nil {
		return nil, rpcError(err)
	}
	return connect.NewResponse(&v1.PlaceOrderResponse{Order: orderToProto(o)}), nil
}

func ordersToProto(list []orders.Order) []*v1.Order {
	out := make([]*v1.Order, 0, len(list))
	for _, o := range list {
		out = append(out, orderToProto(o))
	}
	return out
}

func (s *orderServer) ListMyOrders(ctx context.Context, req *connect.Request[v1.ListMyOrdersRequest]) (*connect.Response[v1.ListMyOrdersResponse], error) {
	a, err := s.sessions.account(ctx, req.Header())
	if err != nil {
		return nil, err
	}
	list, err := s.deps.Orders.BuyerOrders(ctx, a)
	if err != nil {
		return nil, rpcError(err)
	}
	return connect.NewResponse(&v1.ListMyOrdersResponse{Orders: ordersToProto(list)}), nil
}

func (s *orderServer) ListStoreOrders(ctx context.Context, req *connect.Request[v1.ListStoreOrdersRequest]) (*connect.Response[v1.ListStoreOrdersResponse], error) {
	a, err := s.sessions.account(ctx, req.Header())
	if err != nil {
		return nil, err
	}
	list, err := s.deps.Orders.StoreOrders(ctx, a)
	if err != nil {
		return nil, rpcError(err)
	}
	return connect.NewResponse(&v1.ListStoreOrdersResponse{Orders: ordersToProto(list)}), nil
}

func (s *orderServer) GetOrder(ctx context.Context, req *connect.Request[v1.GetOrderRequest]) (*connect.Response[v1.GetOrderResponse], error) {
	return one(s, ctx, req, req.Msg.GetOrderId(), s.deps.Orders.Get, func(o *v1.Order) *v1.GetOrderResponse { return &v1.GetOrderResponse{Order: o} })
}

func (s *orderServer) AcceptOrder(ctx context.Context, req *connect.Request[v1.AcceptOrderRequest]) (*connect.Response[v1.AcceptOrderResponse], error) {
	accept := func(ctx context.Context, a accounts.Account, id int64) (orders.Order, error) {
		return s.deps.Orders.Accept(ctx, a, id, req.Msg.GetSoldOutLineIds())
	}
	return one(s, ctx, req, req.Msg.GetOrderId(), accept, func(o *v1.Order) *v1.AcceptOrderResponse { return &v1.AcceptOrderResponse{Order: o} })
}

func (s *orderServer) RejectOrder(ctx context.Context, req *connect.Request[v1.RejectOrderRequest]) (*connect.Response[v1.RejectOrderResponse], error) {
	return one(s, ctx, req, req.Msg.GetOrderId(), s.deps.Orders.Reject, func(o *v1.Order) *v1.RejectOrderResponse { return &v1.RejectOrderResponse{Order: o} })
}

func (s *orderServer) ConfirmOrderChange(ctx context.Context, req *connect.Request[v1.ConfirmOrderChangeRequest]) (*connect.Response[v1.ConfirmOrderChangeResponse], error) {
	return one(s, ctx, req, req.Msg.GetOrderId(), s.deps.Orders.ConfirmChange, func(o *v1.Order) *v1.ConfirmOrderChangeResponse {
		return &v1.ConfirmOrderChangeResponse{Order: o}
	})
}

func (s *orderServer) CancelOrder(ctx context.Context, req *connect.Request[v1.CancelOrderRequest]) (*connect.Response[v1.CancelOrderResponse], error) {
	return one(s, ctx, req, req.Msg.GetOrderId(), s.deps.Orders.Cancel, func(o *v1.Order) *v1.CancelOrderResponse { return &v1.CancelOrderResponse{Order: o} })
}

func (s *orderServer) MarkOrderReady(ctx context.Context, req *connect.Request[v1.MarkOrderReadyRequest]) (*connect.Response[v1.MarkOrderReadyResponse], error) {
	return one(s, ctx, req, req.Msg.GetOrderId(), s.deps.Orders.MarkReady, func(o *v1.Order) *v1.MarkOrderReadyResponse { return &v1.MarkOrderReadyResponse{Order: o} })
}

func (s *orderServer) MarkOrderHandedOver(ctx context.Context, req *connect.Request[v1.MarkOrderHandedOverRequest]) (*connect.Response[v1.MarkOrderHandedOverResponse], error) {
	return one(s, ctx, req, req.Msg.GetOrderId(), s.deps.Orders.MarkHandedOver, func(o *v1.Order) *v1.MarkOrderHandedOverResponse {
		return &v1.MarkOrderHandedOverResponse{Order: o}
	})
}

func (s *orderServer) ConfirmOrderReceived(ctx context.Context, req *connect.Request[v1.ConfirmOrderReceivedRequest]) (*connect.Response[v1.ConfirmOrderReceivedResponse], error) {
	return one(s, ctx, req, req.Msg.GetOrderId(), s.deps.Orders.ConfirmReceived, func(o *v1.Order) *v1.ConfirmOrderReceivedResponse {
		return &v1.ConfirmOrderReceivedResponse{Order: o}
	})
}

var orderStatuses = map[orders.Status]v1.OrderStatus{
	orders.StatusPlaced:     v1.OrderStatus_ORDER_STATUS_PLACED,
	orders.StatusChanged:    v1.OrderStatus_ORDER_STATUS_CHANGED,
	orders.StatusAccepted:   v1.OrderStatus_ORDER_STATUS_ACCEPTED,
	orders.StatusReady:      v1.OrderStatus_ORDER_STATUS_READY,
	orders.StatusHandedOver: v1.OrderStatus_ORDER_STATUS_HANDED_OVER,
	orders.StatusReceived:   v1.OrderStatus_ORDER_STATUS_RECEIVED,
	orders.StatusRejected:   v1.OrderStatus_ORDER_STATUS_REJECTED,
	orders.StatusCancelled:  v1.OrderStatus_ORDER_STATUS_CANCELLED,
	orders.StatusExpired:    v1.OrderStatus_ORDER_STATUS_EXPIRED,
}

var orderParties = map[orders.Party]v1.OrderParty{orders.PartyBuyer: v1.OrderParty_ORDER_PARTY_BUYER, orders.PartyStore: v1.OrderParty_ORDER_PARTY_STORE}

func orderToProto(o orders.Order) *v1.Order {
	handover := v1.Handover_HANDOVER_PICKUP
	if o.Handover == orders.HandoverDelivery {
		handover = v1.Handover_HANDOVER_DELIVERY
	}
	out := &v1.Order{
		Id: o.ID, Code: o.Code, StoreId: o.StoreID, StoreName: o.StoreName, StorePhone: o.StorePhone, StoreArea: o.StoreArea, StoreAddress: o.StoreAddr,
		BuyerId: o.BuyerID, BuyerName: o.BuyerName, BuyerPhone: o.BuyerPhone,
		Handover: handover, Address: o.Address, Note: o.Note, DeliveryFee: o.DeliveryFee,
		Status: orderStatuses[o.Status], CancelledBy: orderParties[o.CancelledBy],
		Subtotal: o.Subtotal(), Total: o.Total(), Lines: make([]*v1.OrderLine, 0, len(o.Lines)),
		CreatedAt: timestamppb.New(o.CreatedAt), UpdatedAt: timestamppb.New(o.UpdatedAt),
		AnswerBy: optionalTime(o.AnswerBy), ReadyAt: optionalTime(o.ReadyAt), HandedOverAt: optionalTime(o.HandedOverAt), ReceivedAt: optionalTime(o.ReceivedAt),
	}
	for _, l := range o.Lines {
		line := &v1.OrderLine{Id: l.ID, ProductId: l.ProductID, Name: l.Name, Unit: l.Unit, Price: l.Price, Quantity: int32(l.Quantity), SoldOut: l.SoldOut}
		if l.PhotoKey != "" {
			line.PhotoUrl = photos.URL(l.PhotoKey)
		}
		out.Lines = append(out.Lines, line)
	}
	return out
}
