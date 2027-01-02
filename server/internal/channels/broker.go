package channels

import "github.com/meshery/meshkit/broker"

var (
	BrokerPublish   = "broker-publish"
	BrokerSubscribe = "broker-subscribe"
)

func NewBrokerSubscribeChannel() BrokerSubscribeChannel {
	return make(chan *broker.Message)
}

type BrokerSubscribeChannel chan *broker.Message

func (ch BrokerSubscribeChannel) Stop() {
	<-ch
}
