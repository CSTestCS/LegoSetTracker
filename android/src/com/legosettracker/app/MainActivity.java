package com.legosettracker.app;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.ActivityNotFoundException;
import android.content.Context;
import android.content.Intent;
import android.content.pm.ApplicationInfo;
import android.net.Uri;
import android.os.Bundle;
import android.util.Base64;
import android.webkit.JavascriptInterface;
import android.webkit.RenderProcessGoneDetail;
import android.webkit.ValueCallback;
import android.webkit.WebChromeClient;
import android.webkit.WebResourceRequest;
import android.webkit.WebResourceResponse;
import android.webkit.WebSettings;
import android.webkit.WebView;
import android.webkit.WebViewClient;
import android.widget.Toast;
import java.io.ByteArrayInputStream;
import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.OutputStream;
import java.nio.ByteBuffer;
import java.nio.charset.StandardCharsets;
import java.util.Collections;
import java.util.HashMap;
import java.util.Iterator;
import java.util.Map;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import org.json.JSONException;
import org.json.JSONObject;

/** The window: a web view whose every request is answered inside the app. */
public final class MainActivity extends Activity {
    private static final String HOST = "app.invalid", HOME = "https://" + HOST + "/";
    private static final int PICK = 1, SAVE = 2;
    private static final ExecutorService worker = Executors.newFixedThreadPool(2);

    private WebView web;
    private ValueCallback<Uri[]> picking;
    private String saving; // the address of the file being saved

    static File dataDir(Context c) { return new File(c.getFilesDir(), "data"); }

    @Override protected void onCreate(Bundle state) {
        super.onCreate(state);
        if (state != null) saving = state.getString("saving");
        String error = Core.start(getPackageCodePath(), dataDir(this).getPath(), new File(getCacheDir(), "app").getPath());
        if (!error.isEmpty()) {
            new AlertDialog.Builder(this).setTitle("Lego Set Tracker could not start").setMessage(error)
                .setPositiveButton("Close", null).setOnDismissListener(d -> finish()).show();
            return;
        }
        if ((getApplicationInfo().flags & ApplicationInfo.FLAG_DEBUGGABLE) != 0) WebView.setWebContentsDebuggingEnabled(true); // test builds
        for (File f : getCacheDir().listFiles((dir, name) -> name.startsWith("upload-"))) f.delete(); // cut off last time
        web = new WebView(this);
        web.setBackgroundColor(getColor(R.color.page));
        WebSettings s = web.getSettings();
        s.setJavaScriptEnabled(true);
        s.setAllowFileAccess(false);
        s.setAllowContentAccess(true); // files the user picks
        s.setTextZoom(Math.round(getResources().getConfiguration().fontScale * 100));
        web.setWebViewClient(new Client());
        web.setWebChromeClient(new Chrome());
        web.addJavascriptInterface(new Bridge(), "Android");
        setContentView(web);
        web.loadUrl(HOME);
    }

    @Override protected void onSaveInstanceState(Bundle state) {
        super.onSaveInstanceState(state);
        state.putString("saving", saving);
    }

    @Override protected void onDestroy() {
        if (web != null) web.destroy();
        web = null;
        super.onDestroy();
    }

    @Override public void onBackPressed() {
        if (web == null) { super.onBackPressed(); return; }
        web.evaluateJavascript("androidBack()", closed -> {
            if ("true".equals(closed) || web == null) return;
            if (web.canGoBack()) web.goBack(); else finish();
        });
    }

    private void say(String text) {
        runOnUiThread(() -> Toast.makeText(this, text, Toast.LENGTH_LONG).show());
    }

    /* The Go side's answers */

    private static final class Answer {
        final int status;
        final Map<String, String> headers = new HashMap<>();
        final byte[] all;
        final int bodyAt;

        Answer(String method, String path, String bodyFile) {
            all = Core.ask(method, path, bodyFile);
            int n = ByteBuffer.wrap(all).getInt();
            bodyAt = 4 + n;
            try {
                JSONObject head = new JSONObject(new String(all, 4, n, StandardCharsets.UTF_8));
                status = head.getInt("status");
                JSONObject h = head.getJSONObject("headers");
                for (Iterator<String> i = h.keys(); i.hasNext();) {
                    String k = i.next();
                    headers.put(k, h.getString(k));
                }
            } catch (JSONException e) {
                throw new IllegalStateException(e);
            }
        }

        int size() { return all.length - bodyAt; }
    }

    private static WebResourceResponse empty(int status) {
        return new WebResourceResponse("text/plain", "utf-8", status, "None", Collections.emptyMap(), new ByteArrayInputStream(new byte[0]));
    }

    private final class Client extends WebViewClient {
        @Override public WebResourceResponse shouldInterceptRequest(WebView v, WebResourceRequest r) {
            Uri u = r.getUrl();
            if (!HOST.equals(u.getHost()) || !"GET".equals(r.getMethod())) return empty(403);
            String path = u.getEncodedPath() + (u.getEncodedQuery() == null ? "" : "?" + u.getEncodedQuery());
            Answer a = new Answer("GET", path, "");
            String type = a.headers.containsKey("Content-Type") ? a.headers.get("Content-Type") : "text/plain";
            int cut = type.indexOf(';');
            return new WebResourceResponse(cut < 0 ? type : type.substring(0, cut), "utf-8", a.status, a.status == 200 ? "OK" : "Error",
                a.headers, new ByteArrayInputStream(a.all, a.bodyAt, a.size()));
        }

        @Override public boolean shouldOverrideUrlLoading(WebView v, WebResourceRequest r) {
            return !HOST.equals(r.getUrl().getHost());
        }

        @Override public boolean onRenderProcessGone(WebView v, RenderProcessGoneDetail d) {
            web = null; // Android ended the page to free memory; everything is saved already
            v.destroy();
            recreate();
            return true;
        }
    }

    /* Choosing files */

    private final class Chrome extends WebChromeClient {
        @Override public boolean onShowFileChooser(WebView v, ValueCallback<Uri[]> done, FileChooserParams p) {
            if (picking != null) picking.onReceiveValue(null);
            picking = done;
            boolean pdf = String.join(",", p.getAcceptTypes()).contains("pdf");
            Intent i = new Intent(Intent.ACTION_OPEN_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE).setType(pdf ? "application/pdf" : "*/*")
                .putExtra(Intent.EXTRA_ALLOW_MULTIPLE, p.getMode() == FileChooserParams.MODE_OPEN_MULTIPLE);
            try {
                startActivityForResult(i, PICK);
            } catch (ActivityNotFoundException e) {
                picking = null;
                say("This phone has no app for choosing files.");
                return false;
            }
            return true;
        }
    }

    @Override protected void onActivityResult(int request, int result, Intent data) {
        if (request == PICK && picking != null) {
            Uri[] files = null;
            if (result == RESULT_OK && data != null) {
                if (data.getClipData() != null) {
                    files = new Uri[data.getClipData().getItemCount()];
                    for (int i = 0; i < files.length; i++) files[i] = data.getClipData().getItemAt(i).getUri();
                } else if (data.getData() != null) {
                    files = new Uri[] {data.getData()};
                }
            }
            picking.onReceiveValue(files);
            picking = null;
        }
        if (request == SAVE) {
            String path = saving;
            saving = null;
            if (result != RESULT_OK || data == null || data.getData() == null || path == null) return;
            Uri to = data.getData();
            worker.execute(() -> {
                try {
                    Answer a = answerWhenReady(path);
                    if (a.status != 200) throw new IOException("the app gave no file");
                    try (OutputStream out = getContentResolver().openOutputStream(to, "w")) {
                        out.write(a.all, a.bodyAt, a.size());
                    }
                    say("File saved");
                } catch (IOException | RuntimeException e) {
                    say("The file could not be saved: " + e.getMessage());
                }
            });
        }
    }

    /** Android may have restarted the app meanwhile, and then the catalogue needs a moment. */
    private static Answer answerWhenReady(String path) {
        for (int i = 0; ; i++) {
            Answer a = new Answer("GET", path, "");
            if (a.status != 503 || i > 120) return a;
            try { Thread.sleep(500); } catch (InterruptedException e) { return a; }
        }
    }

    /* Called by web/android.js. Only the app's own page is ever loaded. */

    private final class Bridge {
        private File part(int id) { return new File(getCacheDir(), "upload-" + id); }

        @JavascriptInterface public boolean upload(int id, String base64) {
            try (FileOutputStream f = new FileOutputStream(part(id), true)) {
                f.write(Base64.decode(base64, Base64.DEFAULT));
                return true;
            } catch (IOException e) {
                part(id).delete();
                return false;
            }
        }

        @JavascriptInterface public void send(int id, String method, String path) {
            worker.execute(() -> {
                File body = part(id);
                Answer a = new Answer(method, path, body.exists() ? body.getPath() : "");
                body.delete();
                String text = JSONObject.quote(new String(a.all, a.bodyAt, a.size(), StandardCharsets.UTF_8));
                runOnUiThread(() -> {
                    if (web != null) web.evaluateJavascript("androidReply(" + id + "," + a.status + "," + text + ")", null);
                });
            });
        }

        @JavascriptInterface public void open(String url) {
            Uri u = Uri.parse(url);
            if (!"https".equals(u.getScheme())) return;
            try {
                startActivity(new Intent(Intent.ACTION_VIEW, u).addCategory(Intent.CATEGORY_BROWSABLE));
            } catch (ActivityNotFoundException e) {
                say("This phone has no web browser.");
            }
        }

        @JavascriptInterface public void save(String path, String name) {
            runOnUiThread(() -> {
                saving = path;
                Intent i = new Intent(Intent.ACTION_CREATE_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE)
                    .setType(name.endsWith(".csv") ? "text/csv" : "application/zip").putExtra(Intent.EXTRA_TITLE, name);
                try {
                    startActivityForResult(i, SAVE);
                } catch (ActivityNotFoundException e) {
                    say("This phone has no app for saving files.");
                }
            });
        }

        @JavascriptInterface public void pdf(String id, String title) {
            File f = PdfProvider.file(dataDir(MainActivity.this), id);
            if (f == null || !f.exists()) { say("That PDF is no longer attached."); return; }
            Uri u = new Uri.Builder().scheme("content").authority("com.legosettracker.app.pdf").appendPath(id).appendPath(title + ".pdf").build();
            try {
                startActivity(new Intent(Intent.ACTION_VIEW).setDataAndType(u, "application/pdf").addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION));
            } catch (ActivityNotFoundException e) {
                say("Install a PDF viewer to open this file.");
            }
        }
    }
}
