package com.legosettracker.app;

/** The part of the app shared with the Windows version, written in Go (android.go). */
final class Core {
    static { System.loadLibrary("core"); }

    /** Opens the user's list; returns what went wrong, or "". */
    static native String start(String apk, String dataDir, String cacheDir);

    /** Runs one request. See ask() in android.go for the form of the answer. */
    static native byte[] ask(String method, String path, String bodyFile);

    private Core() {}
}
