package com.legosettracker.app;

import android.content.ContentProvider;
import android.content.ContentValues;
import android.database.Cursor;
import android.database.MatrixCursor;
import android.net.Uri;
import android.os.ParcelFileDescriptor;
import android.provider.OpenableColumns;
import java.io.File;
import java.io.FileNotFoundException;

/** Lets a PDF viewer read the one attached PDF the user opens: content://…/id/title.pdf */
public final class PdfProvider extends ContentProvider {
    static File file(File dataDir, String id) {
        return id != null && id.matches("[0-9a-f]{24}") ? new File(dataDir, "attached-pdfs/" + id + ".pdf") : null;
    }

    private File file(Uri uri) {
        return uri.getPathSegments().size() == 2 ? file(MainActivity.dataDir(getContext()), uri.getPathSegments().get(0)) : null;
    }

    @Override public boolean onCreate() { return true; }

    @Override public String getType(Uri uri) { return "application/pdf"; }

    @Override public ParcelFileDescriptor openFile(Uri uri, String mode) throws FileNotFoundException {
        File f = file(uri);
        if (f == null || !"r".equals(mode)) throw new FileNotFoundException();
        return ParcelFileDescriptor.open(f, ParcelFileDescriptor.MODE_READ_ONLY);
    }

    @Override public Cursor query(Uri uri, String[] columns, String where, String[] args, String order) {
        File f = file(uri);
        if (columns == null) columns = new String[] {OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE};
        MatrixCursor c = new MatrixCursor(columns);
        if (f != null && f.exists()) {
            MatrixCursor.RowBuilder row = c.newRow();
            for (String k : columns) {
                row.add(OpenableColumns.DISPLAY_NAME.equals(k) ? uri.getLastPathSegment() : OpenableColumns.SIZE.equals(k) ? (Object) f.length() : null);
            }
        }
        return c;
    }

    @Override public Uri insert(Uri uri, ContentValues v) { throw new UnsupportedOperationException(); }
    @Override public int delete(Uri uri, String where, String[] args) { throw new UnsupportedOperationException(); }
    @Override public int update(Uri uri, ContentValues v, String where, String[] args) { throw new UnsupportedOperationException(); }
}
