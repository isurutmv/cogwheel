package redis

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Publish sends a message to a pub/sub channel and returns how many
// subscribers received it.
func (c *Client) Publish(ctx context.Context, channel, message string) (int64, error) {
	return Int(c.Do(ctx, "PUBLISH", channel, message))
}

// Message is a pub/sub message.
type Message struct {
	Channel string
	Payload string
}

// Subscription receives messages from pub/sub channels on its own connection.
type Subscription struct {
	c  *Client
	cn *conn
}

// Subscribe opens a connection subscribed to channels. Read with Receive and
// call Close when done; if Receive fails, subscribe again.
func (c *Client) Subscribe(ctx context.Context, channels ...string) (*Subscription, error) {
	if len(channels) == 0 {
		return nil, errors.New("redis: no channels to subscribe to")
	}
	cn, err := c.dial(ctx)
	if err != nil {
		return nil, err
	}
	s := &Subscription{c: c, cn: cn}
	args := append([]any{"SUBSCRIBE"}, toAny(channels)...)
	cmd, err := appendCommand(nil, args)
	if err != nil {
		cn.nc.Close()
		return nil, err
	}
	_ = cn.nc.SetDeadline(time.Now().Add(c.cfg.WriteTimeout + c.cfg.ReadTimeout))
	if _, err := cn.nc.Write(cmd); err != nil {
		cn.nc.Close()
		return nil, err
	}
	for range channels { // one confirmation per channel
		v, err := readReply(cn.r)
		if err != nil {
			cn.nc.Close()
			return nil, err
		}
		if arr, ok := v.([]any); !ok || len(arr) < 1 || arr[0] != "subscribe" {
			cn.nc.Close()
			return nil, fmt.Errorf("redis: unexpected reply to SUBSCRIBE: %v", v)
		}
	}
	return s, nil
}

// Receive waits for the next message. Cancelling ctx returns ctx.Err() and
// leaves the subscription unusable.
func (s *Subscription) Receive(ctx context.Context) (Message, error) {
	_ = s.cn.nc.SetDeadline(time.Time{})
	stop := context.AfterFunc(ctx, func() { _ = s.cn.nc.SetDeadline(time.Unix(1, 0)) })
	defer stop()
	for {
		v, err := readReply(s.cn.r)
		if err != nil {
			if ctx.Err() != nil {
				return Message{}, ctx.Err()
			}
			return Message{}, err
		}
		arr, ok := v.([]any)
		if !ok || len(arr) != 3 || arr[0] != "message" {
			continue // a pong or another confirmation
		}
		ch, _ := arr[1].(string)
		payload, _ := arr[2].(string)
		return Message{Channel: ch, Payload: payload}, nil
	}
}

// Close closes the subscription's connection.
func (s *Subscription) Close() error { return s.cn.nc.Close() }
