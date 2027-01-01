package main

import (
	"github.com/wargasipil/san_migration"
	"go.mongodb.org/mongo-driver/v2/bson"
	"gorm.io/gorm"
)

type Seed interface {
	Ensure(e *Executor) error
	IndexName() string
}

type Ops int

const (
	OPS_SEED Ops = iota
	OPS_ENSURE
)

type StackData struct {
	Ops  Ops
	Data []byte
}

type Database struct {
	Old *gorm.DB
	New *gorm.DB
}

type Executor struct {
	stack    *san_migration.Stack[StackData]
	database *Database
}

func (e *Executor) Ensure(seed Seed) error {

	data, err := bson.Marshal(seed)
	if err != nil {
		return err
	}

	e.stack.Push(StackData{
		Ops:  OPS_ENSURE,
		Data: data,
	})

	return err

}

func NewExecutor() (*Executor, error) {
	stack, err := san_migration.NewStack[StackData]("stack_test", san_migration.StackConfig{
		Sync: san_migration.SyncDurable,
	})
	return &Executor{
		stack: stack,
	}, err
}

type Order struct {
	ID uint
}

// Ensure implements [Seed].
func (o *Order) Ensure(e *Executor) error {
	panic("unimplemented")
}

// IndexName implements [Seed].
func (o *Order) IndexName() string {
	panic("unimplemented")
}

func main() {
	execu, err := NewExecutor()

	if err != nil {
		panic(err)
	}

	ord := Order{}

	execu.Ensure(&ord)

}
