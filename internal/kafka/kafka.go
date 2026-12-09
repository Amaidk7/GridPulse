package kafka

import (
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
)

// NewProducer: acks=all (sab replicas ack karein), 10s delivery timeout.
// Idempotent producer band hai aur in-flight 1 hai: retry pe order bana rehta hai,
// aur duplicates ko hamara inbox sambhaal leta hai.
func NewProducer(brokers []string) (*kgo.Client, error) {
	return kgo.NewClient(
		kgo.SeedBrokers(brokers...),
		kgo.RequiredAcks(kgo.AllISRAcks()),
		kgo.DisableIdempotentWrite(),
		kgo.MaxProduceRequestsInflightPerBroker(1),
		kgo.RecordDeliveryTimeout(10*time.Second),
	)
}

// NewConsumer: auto-commit BAND. Offset hum khud commit karte hain,
// sirf durable processing ke baad.
func NewConsumer(brokers []string, group string, topics ...string) (*kgo.Client, error) {
	return kgo.NewClient(
		kgo.SeedBrokers(brokers...),
		kgo.ConsumerGroup(group),
		kgo.ConsumeTopics(topics...),
		kgo.DisableAutoCommit(),
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()),
		// DLQ mein likhne ke liye bhi yehi client use hota hai
		kgo.RequiredAcks(kgo.AllISRAcks()),
		kgo.DisableIdempotentWrite(),
		kgo.MaxProduceRequestsInflightPerBroker(1),
		kgo.RecordDeliveryTimeout(10*time.Second),
	)
}


// NewDirectConsumer bina consumer group ke saare partitions ko END se padhta hai.
// Live dashboard ko sirf "ab se" ke events chahiye, purane nahi, aur koi offset save nahi hota.
func NewDirectConsumer(brokers []string, topics ...string) (*kgo.Client, error) {
	return kgo.NewClient(
		kgo.SeedBrokers(brokers...),
		kgo.ConsumeTopics(topics...),
		kgo.ConsumeResetOffset(kgo.NewOffset().AtEnd()),
	)
}




// HeaderMap Kafka record ke headers ko map banata hai (traceparent nikalne ke liye).
func HeaderMap(hs []kgo.RecordHeader) map[string]string {
	m := make(map[string]string, len(hs))
	for _, h := range hs {
		m[h.Key] = string(h.Value)
	}
	return m
}
