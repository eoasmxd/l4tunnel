// Copyright 2026 eoasmxd (Modified for L4Tunnel)
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package utils

import (
	"bytes"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"strings"
	"time"
)

const (
	tlsRecordTypeHandshake  byte = 0x16
	tlsRecordMajorVersion   byte = 0x03
	tlsRecordHeaderLen           = 5
	maxTLSRecordPayloadLen       = 16 * 1024
	maxClientHelloPeekBytes      = maxTLSRecordPayloadLen + tlsRecordHeaderLen
)

var (
	errSNIPeekAborted  = errors.New("sni peek aborted")
	errSNIPeekReadOnly = errors.New("sni peek connection is read-only")
)

type rawErrorTrackingReader struct {
	reader  io.Reader
	readErr error
}

func (tracker *rawErrorTrackingReader) Read(buffer []byte) (int, error) {
	bytesRead, err := tracker.reader.Read(buffer)
	if err != nil {
		tracker.readErr = err
	}
	return bytesRead, err
}

type sniPeekConn struct {
	reader  io.Reader
	rawConn net.Conn
}

func (peekConn *sniPeekConn) Read(buffer []byte) (int, error) {
	return peekConn.reader.Read(buffer)
}

func (peekConn *sniPeekConn) Write(_ []byte) (int, error) {
	return 0, errSNIPeekReadOnly
}

func (peekConn *sniPeekConn) Close() error {
	return nil
}

func (peekConn *sniPeekConn) LocalAddr() net.Addr {
	return peekConn.rawConn.LocalAddr()
}

func (peekConn *sniPeekConn) RemoteAddr() net.Addr {
	return peekConn.rawConn.RemoteAddr()
}

func (peekConn *sniPeekConn) SetDeadline(_ time.Time) error {
	return nil
}

func (peekConn *sniPeekConn) SetReadDeadline(_ time.Time) error {
	return nil
}

func (peekConn *sniPeekConn) SetWriteDeadline(_ time.Time) error {
	return nil
}

func looksLikeTLSHandshakePrefix(prefix []byte) bool {
	if len(prefix) == 0 || prefix[0] != tlsRecordTypeHandshake {
		return false
	}
	if len(prefix) >= 2 && prefix[1] != tlsRecordMajorVersion {
		return false
	}
	if len(prefix) >= tlsRecordHeaderLen {
		recordLen := int(prefix[3])<<8 | int(prefix[4])
		if recordLen == 0 || recordLen > maxTLSRecordPayloadLen {
			return false
		}
	}
	return true
}

func isPeekFallbackError(err error) bool {
	if errors.Is(err, io.EOF) {
		return true
	}
	if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
		return true
	}
	return false
}

// PeekClientHelloSNI 非破坏性地预读连接首包并解析 TLS ClientHello 中的 SNI，超时或非 TLS 时返回已读字节。
// PeekClientHelloSNI non-destructively peeks the initial bytes to extract TLS ClientHello SNI, returning buffered bytes on timeout or non-TLS traffic.
func PeekClientHelloSNI(rawConn net.Conn, firstByteTimeout, handshakeTimeout time.Duration) (serverName string, peekedBytes []byte, err error) {
	if firstByteTimeout > 0 {
		_ = rawConn.SetReadDeadline(time.Now().Add(firstByteTimeout))
	} else {
		_ = rawConn.SetReadDeadline(time.Time{})
	}

	var initialHeader [tlsRecordHeaderLen]byte
	bytesRead, readErr := rawConn.Read(initialHeader[:])
	if bytesRead == 0 {
		_ = rawConn.SetReadDeadline(time.Time{})
		if netErr, ok := readErr.(net.Error); ok && netErr.Timeout() {
			return "", nil, nil
		}
		return "", nil, readErr
	}

	initialBytes := append([]byte(nil), initialHeader[:bytesRead]...)
	if !looksLikeTLSHandshakePrefix(initialBytes) {
		_ = rawConn.SetReadDeadline(time.Time{})
		return "", initialBytes, nil
	}
	if readErr != nil {
		_ = rawConn.SetReadDeadline(time.Time{})
		if isPeekFallbackError(readErr) {
			return "", initialBytes, nil
		}
		return "", nil, readErr
	}

	defer func() {
		_ = rawConn.SetReadDeadline(time.Time{})
	}()
	if handshakeTimeout > 0 {
		_ = rawConn.SetReadDeadline(time.Now().Add(handshakeTimeout))
	} else {
		_ = rawConn.SetReadDeadline(time.Time{})
	}

	captureBuffer := bytes.NewBuffer(make([]byte, 0, len(initialBytes)+512))
	_, _ = captureBuffer.Write(initialBytes)
	trackingReader := &rawErrorTrackingReader{reader: rawConn}
	limitedReader := io.LimitReader(trackingReader, int64(maxClientHelloPeekBytes-len(initialBytes)))
	replayReader := io.MultiReader(
		bytes.NewReader(initialBytes),
		io.TeeReader(limitedReader, captureBuffer),
	)
	peekConn := &sniPeekConn{
		reader:  replayReader,
		rawConn: rawConn,
	}

	var (
		capturedServerName string
		helloCaptured      bool
	)
	peekTLSConfig := &tls.Config{
		GetConfigForClient: func(helloInfo *tls.ClientHelloInfo) (*tls.Config, error) {
			capturedServerName = helloInfo.ServerName
			helloCaptured = true
			return nil, errSNIPeekAborted
		},
	}

	_ = tls.Server(peekConn, peekTLSConfig).Handshake()
	if helloCaptured {
		normalizedName := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(capturedServerName)), ".")
		return normalizedName, captureBuffer.Bytes(), nil
	}
	if trackingReader.readErr != nil {
		if isPeekFallbackError(trackingReader.readErr) {
			return "", captureBuffer.Bytes(), nil
		}
		return "", nil, trackingReader.readErr
	}
	return "", captureBuffer.Bytes(), nil
}

type prefixedConn struct {
	net.Conn
	remainingPrefix []byte
}

// NewPrefixedConn 将预读字节前置到原始连接之前，使下游读取完整数据流。
// NewPrefixedConn prepends peeked bytes before the underlying connection so downstream readers receive the full stream.
func NewPrefixedConn(rawConn net.Conn, prefix []byte) net.Conn {
	if len(prefix) == 0 {
		return rawConn
	}
	return &prefixedConn{
		Conn:            rawConn,
		remainingPrefix: prefix,
	}
}

func (conn *prefixedConn) Read(buffer []byte) (int, error) {
	if len(conn.remainingPrefix) > 0 {
		copied := copy(buffer, conn.remainingPrefix)
		if copied == len(conn.remainingPrefix) {
			conn.remainingPrefix = nil
		} else {
			conn.remainingPrefix = conn.remainingPrefix[copied:]
		}
		return copied, nil
	}
	return conn.Conn.Read(buffer)
}

// JoinWithPrefix 先将预读字节写入目标连接，再直接使用裸连接双向转发以保留内核零拷贝能力。
// JoinWithPrefix writes peeked bytes to targetConn first and then joins the raw connections to preserve kernel zero-copy.
func JoinWithPrefix(targetConn, clientConn net.Conn, prefix []byte) {
	for written := 0; written < len(prefix); {
		bytesWritten, writeErr := targetConn.Write(prefix[written:])
		written += bytesWritten
		if writeErr != nil || bytesWritten == 0 {
			targetConn.Close()
			clientConn.Close()
			return
		}
	}
	Join(targetConn, clientConn)
}

