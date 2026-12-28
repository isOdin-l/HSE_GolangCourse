package broker

// Заголовок сообщения брокера
type Header struct {
	Key   string
	Value []byte
}

// Сообщение брокера без привязки к библиотеке клиента
type Message struct {
	Topic     string
	Partition int32
	Offset    int64
	Key       []byte
	Value     []byte
	Headers   []Header
}
