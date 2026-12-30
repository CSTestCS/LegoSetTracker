//go:build android || jnitest

package main

// The Android app loads this program as a library and calls it directly. There
// is no network socket: the app has no permission to use one.

/*
#include <jni.h>
#include <stdlib.h>
static const char *str(JNIEnv *e, jstring s) { return (*e)->GetStringUTFChars(e, s, 0); }
static void strFree(JNIEnv *e, jstring s, const char *c) { (*e)->ReleaseStringUTFChars(e, s, c); }
static jstring newStr(JNIEnv *e, const char *c) { return (*e)->NewStringUTF(e, c); }
static jbyteArray newBytes(JNIEnv *e, const void *p, jsize n) {
	jbyteArray a = (*e)->NewByteArray(e, n);
	if (a) (*e)->SetByteArrayRegion(e, a, 0, n, p);
	return a;
}
*/
import "C"

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"os"
	"runtime/debug"
	"sync"
	"unsafe"
)

const appHost = "app.invalid" // never looked up; the app answers for it

var (
	phoneOnce sync.Once
	phone     http.Handler
	phoneErr  error
)

func startPhone(apk, dataDir, cacheDir string) (http.Handler, error) {
	debug.SetGCPercent(40) // small phones have little memory to spare
	z, err := zip.OpenReader(apk)
	if err != nil {
		return nil, err
	}
	a, err := newApp(dataDir, cacheDir)
	if err != nil {
		return nil, err
	}
	a.offline = true
	if a.bundled, err = fs.Sub(z, "assets/catalog"); err != nil {
		return nil, err
	}
	a.start()
	return a.handler(appHost), nil
}

// memoryReply collects a response.
type memoryReply struct {
	head   http.Header
	status int
	body   bytes.Buffer
}

func (m *memoryReply) Header() http.Header { return m.head }
func (m *memoryReply) WriteHeader(s int) {
	if m.status == 0 {
		m.status = s
	}
}
func (m *memoryReply) Write(b []byte) (int, error) { m.WriteHeader(200); return m.body.Write(b) }

// ask runs one request. The answer is the length of the header as four bytes,
// the header as JSON, and then the body.
func ask(h http.Handler, method, path, bodyFile string) []byte {
	m := &memoryReply{head: http.Header{}}
	func() {
		defer func() {
			if p := recover(); p != nil {
				m = &memoryReply{head: http.Header{}}
				fail(m, 500, "Something went wrong.")
			}
		}()
		var body io.Reader
		if bodyFile != "" {
			f, err := os.Open(bodyFile)
			if err != nil {
				fail(m, 500, "The file could not be read: "+err.Error())
				return
			}
			defer f.Close()
			body = f
		}
		r, err := http.NewRequest(method, "https://"+appHost+path, body)
		if err != nil {
			fail(m, 400, "Invalid request.")
			return
		}
		r.Header.Set("X-App", "1")
		h.ServeHTTP(m, r)
		m.WriteHeader(200)
	}()
	head := map[string]string{}
	for k := range m.head {
		head[k] = m.head.Get(k)
	}
	j, _ := json.Marshal(obj{"status": m.status, "headers": head})
	out := make([]byte, 4, 4+len(j)+m.body.Len())
	binary.BigEndian.PutUint32(out, uint32(len(j)))
	return append(append(out, j...), m.body.Bytes()...)
}

func goString(e *C.JNIEnv, s C.jstring) string {
	c := C.str(e, s)
	defer C.strFree(e, s, c)
	return C.GoString(c)
}

// Java_com_legosettracker_app_Core_start returns what went wrong, or "".
//
//export Java_com_legosettracker_app_Core_start
func Java_com_legosettracker_app_Core_start(e *C.JNIEnv, _ C.jclass, apk, data, cache C.jstring) C.jstring {
	a, d, c := goString(e, apk), goString(e, data), goString(e, cache)
	phoneOnce.Do(func() { phone, phoneErr = startPhone(a, d, c) })
	msg := ""
	if phoneErr != nil {
		msg = phoneErr.Error()
	}
	p := C.CString(msg)
	defer C.free(unsafe.Pointer(p))
	return C.newStr(e, p)
}

//export Java_com_legosettracker_app_Core_ask
func Java_com_legosettracker_app_Core_ask(e *C.JNIEnv, _ C.jclass, method, path, bodyFile C.jstring) C.jbyteArray {
	b := ask(phone, goString(e, method), goString(e, path), goString(e, bodyFile))
	return C.newBytes(e, unsafe.Pointer(&b[0]), C.jsize(len(b)))
}
