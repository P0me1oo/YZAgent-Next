package panel

import (
	"bytes"
	"compress/gzip"
	"io"
	"strings"
	"sync"
)

const httpCompressThreshold = 1024

var agentGzipWriterPool = sync.Pool{
	New: func() any {
		gw, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
		return gw
	},
}

var agentGzipReaderPool = sync.Pool{}

var agentCompressBufPool = sync.Pool{
	New: func() any {
		return bytes.NewBuffer(make([]byte, 0, 4096))
	},
}

func compressGzipPayload(raw []byte) (*bytes.Buffer, error) {
	buf := agentCompressBufPool.Get().(*bytes.Buffer)
	buf.Reset()
	gw := agentGzipWriterPool.Get().(*gzip.Writer)
	gw.Reset(buf)
	_, writeErr := gw.Write(raw)
	closeErr := gw.Close()
	gw.Reset(io.Discard)
	agentGzipWriterPool.Put(gw)
	if writeErr != nil {
		releaseCompressBuffer(buf)
		return nil, writeErr
	}
	if closeErr != nil {
		releaseCompressBuffer(buf)
		return nil, closeErr
	}
	return buf, nil
}

func releaseCompressBuffer(buf *bytes.Buffer) {
	if buf == nil {
		return
	}
	if buf.Cap() <= 256<<10 {
		buf.Reset()
		agentCompressBufPool.Put(buf)
	}
}

type pooledAgentGzipBody struct {
	reader *gzip.Reader
	raw    io.Closer
	closed bool
}

func wrapGzipResponseBody(raw io.ReadCloser) (io.ReadCloser, error) {
	if cached := agentGzipReaderPool.Get(); cached != nil {
		gr := cached.(*gzip.Reader)
		if err := gr.Reset(raw); err != nil {
			agentGzipReaderPool.Put(gr)
			return nil, err
		}
		return &pooledAgentGzipBody{reader: gr, raw: raw}, nil
	}
	gr, err := gzip.NewReader(raw)
	if err != nil {
		return nil, err
	}
	return &pooledAgentGzipBody{reader: gr, raw: raw}, nil
}

func (g *pooledAgentGzipBody) Read(p []byte) (int, error) {
	return g.reader.Read(p)
}

func (g *pooledAgentGzipBody) Close() error {
	if g.closed {
		return nil
	}
	g.closed = true
	err1 := g.reader.Close()
	agentGzipReaderPool.Put(g.reader)
	g.reader = nil
	err2 := g.raw.Close()
	if err1 != nil {
		return err1
	}
	return err2
}

func headerSupportsGzip(value string) bool {
	for part := range strings.SplitSeq(value, ",") {
		coding, _, _ := strings.Cut(strings.TrimSpace(part), ";")
		if strings.EqualFold(strings.TrimSpace(coding), "gzip") {
			return true
		}
	}
	return false
}
