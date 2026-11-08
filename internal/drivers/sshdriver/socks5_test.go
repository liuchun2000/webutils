package sshdriver

import (
	"context"
	"io"
	"net"
	"testing"
)

func TestDialSOCKS5WithUsernamePassword(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	serverErr := make(chan error, 1)
	go func() {
		c, err := listener.Accept()
		if err != nil {
			serverErr <- err
			return
		}
		defer c.Close()
		buf := make([]byte, 4)
		if _, err = io.ReadFull(c, buf[:2]); err != nil {
			serverErr <- err
			return
		}
		if buf[0] != 5 || buf[1] != 2 {
			serverErr <- io.ErrUnexpectedEOF
			return
		}
		methods := make([]byte, 2)
		if _, err = io.ReadFull(c, methods); err != nil {
			serverErr <- err
			return
		}
		if _, err = c.Write([]byte{5, 2}); err != nil {
			serverErr <- err
			return
		}
		if _, err = io.ReadFull(c, buf[:2]); err != nil {
			serverErr <- err
			return
		}
		u := make([]byte, int(buf[1]))
		if _, err = io.ReadFull(c, u); err != nil {
			serverErr <- err
			return
		}
		if _, err = io.ReadFull(c, buf[:1]); err != nil {
			serverErr <- err
			return
		}
		p := make([]byte, int(buf[0]))
		if _, err = io.ReadFull(c, p); err != nil {
			serverErr <- err
			return
		}
		if string(u) != "foo" || string(p) != "pass" {
			serverErr <- io.ErrUnexpectedEOF
			return
		}
		if _, err = c.Write([]byte{1, 0}); err != nil {
			serverErr <- err
			return
		}
		if _, err = io.ReadFull(c, buf); err != nil {
			serverErr <- err
			return
		}
		n := 4
		if buf[3] == 4 {
			n = 16
		}
		if buf[3] == 3 {
			one := make([]byte, 1)
			if _, err = io.ReadFull(c, one); err != nil {
				serverErr <- err
				return
			}
			n = int(one[0])
		}
		tail := make([]byte, n+2)
		if _, err = io.ReadFull(c, tail); err != nil {
			serverErr <- err
			return
		}
		if _, err = c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0}); err != nil {
			serverErr <- err
			return
		}
		serverErr <- nil
	}()
	conn, err := dialSOCKS5(context.Background(), listener.Addr().String(), "10.0.0.1:22", "foo", "pass")
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
	if err := <-serverErr; err != nil {
		t.Fatal(err)
	}
}
