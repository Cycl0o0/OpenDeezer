/* One window owns the current form, page and poll. Closing it leaves the
 * engine queue running. No GTK pointer crosses the worker boundary. */
typedef struct {
  AdwDialog *dialog;
  GtkBox *body;
  GtkWidget *notice, *content, *submit, *back, *refresh, *empty;
  GtkListBox *list;
  AdwComboRow *quality;
  int levels[3]; /* offered positions can differ from engine values */
  AdwSwitchRow *group, *tags, *lyrics, *replace;
  AdwEntryRow *directory;
  GtkWidget *cancel, *retry, *remove, *prev, *next, *range, *summary;
  char *listener, *scope, *kind, *id, *title, *job;
  guint timer, offset, page;
  gboolean closed, busy, reading, removing;
  char *pending;
} FileView;

typedef struct {
  char *listener, *request, *reply;
  guint page;
  gboolean write, enqueue, remove;
} FileCall;

static void files_send(FileView *v, char *request);
static void files_page(FileView *v);
static void files_poll(FileView *v);

static void files_stop(FileView *v) {
  if (v->timer) { g_source_remove(v->timer); v->timer = 0; }
}

static void files_closed(AdwDialog *dialog, gpointer data) {
  FileView *v = data;
  v->closed = TRUE;
  files_stop(v);
  if (APP && APP->files_dialog == dialog) g_clear_weak_pointer(&APP->files_dialog);
}

static void files_free(gpointer data) {
  FileView *v = data;
  files_stop(v);
  g_free(v->listener); g_free(v->scope); g_free(v->kind); g_free(v->id);
  g_free(v->title); g_free(v->job); g_free(v->pending);
  g_free(v);
}

static gboolean files_current(FileView *v) {
  return !v->closed && APP && APP->files_dialog == v->dialog && can_write_library(APP) &&
         !g_strcmp0(APP->listener_key, v->listener);
}

static void files_call_free(gpointer data) {
  FileCall *x = data;
  g_free(x->listener); g_free(x->request);
  if (x->reply) DZFree(x->reply);
  g_free(x);
}

static void files_worker(GTask *task, gpointer src, gpointer data, GCancellable *cancel) {
  (void)src; (void)cancel;
  FileCall *x = data;
  x->reply = DZFileExportsJSON(x->listener, x->request);
  g_task_return_boolean(task, TRUE);
}

static const char *files_text(JsonObject *o, const char *key) {
  const char *s = form_string(o, key);
  return s ? s : "";
}

static const char *files_message(const char *code) {
  if (!g_strcmp0(code, "premium")) return _("Downloads require Deezer Premium");
  if (!g_strcmp0(code, "preview")) return _("Preview only");
  if (!g_strcmp0(code, "permission")) return _("Choose a writable download folder.");
  if (!g_strcmp0(code, "full")) return _("Dismiss finished downloads to make space.");
  if (!g_strcmp0(code, "changed")) return _("The download changed. Check its progress.");
  if (!g_strcmp0(code, "queued")) return _("Pending");
  if (!g_strcmp0(code, "running")) return _("Downloading…");
  if (!g_strcmp0(code, "completed")) return _("Download complete");
  if (!g_strcmp0(code, "canceled")) return _("Download canceled");
  return _("Download failed.");
}

static void files_notice(FileView *v, const char *text) {
  gtk_label_set_text(GTK_LABEL(v->notice), text ? text : "");
  gtk_widget_set_visible(v->notice, text && *text);
}

static char *files_request(FileView *v, const char *action) {
  g_autoptr(JsonNode) node = json_node_new(JSON_NODE_OBJECT);
  JsonObject *o = json_object_new();
  json_node_take_object(node, o);
  json_object_set_string_member(o, "action", action);
  if (v->scope) json_object_set_string_member(o, "scope", v->scope);
  if (v->job) json_object_set_string_member(o, "job", v->job);
  if (!strcmp(action, "rows")) json_object_set_int_member(o, "offset", v->offset);
  if (!strcmp(action, "enqueue")) {
    json_object_set_string_member(o, "kind", v->kind);
    json_object_set_string_member(o, "id", v->id);
    json_object_set_string_member(o, "directory", gtk_editable_get_text(GTK_EDITABLE(v->directory)));
    json_object_set_int_member(o, "quality", v->levels[adw_combo_row_get_selected(v->quality)]);
    if (adw_switch_row_get_active(v->group))
      json_object_set_string_member(o, "pattern", "{artist}/{album}/{number} {title}");
    json_object_set_boolean_member(o, "metadata", adw_switch_row_get_active(v->tags));
    json_object_set_boolean_member(o, "lyrics", adw_switch_row_get_active(v->lyrics));
    json_object_set_boolean_member(o, "replace", adw_switch_row_get_active(v->replace));
  }
  return json_to_string(node, FALSE);
}

static void files_action(GtkButton *button, gpointer data) {
  FileView *v = data;
  if (!files_current(v) || v->busy || !v->scope || !gtk_widget_is_sensitive(GTK_WIDGET(button))) return;
  const char *action = g_object_get_data(G_OBJECT(button), "action");
  if (!strcmp(action, "enqueue")) {
    const char *dir = gtk_editable_get_text(GTK_EDITABLE(v->directory));
    if (!g_path_is_absolute(dir)) {
      files_notice(v, _("Choose a writable download folder."));
      gtk_widget_grab_focus(GTK_WIDGET(v->directory));
      return;
    }
  }
  /* A click during a poll keeps the exact displayed job and form values. */
  v->removing = !strcmp(action, "remove");
  v->pending = files_request(v, action);
  v->busy = TRUE;
  gtk_widget_set_sensitive(v->content, FALSE);
  files_notice(v, NULL);
  if (!v->reading) files_send(v, g_steal_pointer(&v->pending));
}

static GtkWidget *files_button(FileView *v, const char *label, const char *action) {
  GtkWidget *button = gtk_button_new_with_label(label);
  g_object_set_data(G_OBJECT(button), "action", (gpointer)action);
  g_signal_connect(button, "clicked", G_CALLBACK(files_action), v);
  return button;
}

static void files_enter(GtkListBox *box, GtkListBoxRow *row, gpointer data) {
  (void)box;
  FileView *v = data;
  if (!files_current(v) || v->busy || v->job) return;
  files_notice(v, NULL);
  v->job = g_strdup(g_object_get_data(G_OBJECT(row), "job"));
  files_page(v);
}

static void files_back(GtkButton *button, gpointer data) {
  (void)button;
  FileView *v = data;
  if (v->busy || !files_current(v)) return;
  files_notice(v, NULL);
  g_clear_pointer(&v->job, g_free);
  files_page(v);
}

static void files_move(GtkButton *button, gpointer data) {
  FileView *v = data;
  if (!files_current(v) || v->busy || !gtk_widget_is_sensitive(GTK_WIDGET(button))) return;
  v->page++;
  v->offset = button == GTK_BUTTON(v->prev) ? (v->offset >= 100 ? v->offset - 100 : 0) : v->offset + 100;
  gtk_widget_set_sensitive(v->prev, FALSE);
  gtk_widget_set_sensitive(v->next, FALSE);
  while (gtk_widget_get_first_child(GTK_WIDGET(v->list)))
    gtk_list_box_remove(v->list, gtk_widget_get_first_child(GTK_WIDGET(v->list)));
  if (!v->reading) files_poll(v);
}

static void files_reveal_done(GObject *src, GAsyncResult *result, gpointer data) {
  g_autoptr(AdwDialog) dialog = data;
  FileView *v = g_object_get_data(G_OBJECT(dialog), "files");
  if (!gtk_file_launcher_open_containing_folder_finish(GTK_FILE_LAUNCHER(src), result, NULL) &&
      files_current(v))
    files_notice(v, _("Couldn’t open the download folder."));
}

static void files_reveal(GtkButton *button, gpointer data) {
  FileView *v = data;
  const char *path = g_object_get_data(G_OBJECT(button), "path");
  if (!files_current(v) || !path || !g_path_is_absolute(path)) return;
  g_autoptr(GFile) f = g_file_new_for_path(path);
  g_autoptr(GtkFileLauncher) launcher = gtk_file_launcher_new(f);
  gtk_file_launcher_open_containing_folder(launcher, GTK_WINDOW(APP->win), NULL, files_reveal_done, g_object_ref(v->dialog));
}

static const char *files_quality(gint64 level) {
  if (level == 2) return _("HiFi — FLAC lossless");
  if (level == 1) return _("High — MP3 320 kbps");
  return _("Normal — MP3 128 kbps");
}

static char *files_name(FileView *v, JsonObject *job) {
  const char *kind = files_text(job, "kind");
  const char *name = !strcmp(kind, "album") ? _("Album") : !strcmp(kind, "playlist") ? _("Playlist") : _("Track");
  const char *title = APP->file_names ? g_hash_table_lookup(APP->file_names, files_text(job, "job")) : NULL;
  if (title) return g_strdup(title);
  return g_strdup_printf("%s %s · #%s", name, files_text(job, "id"), files_text(job, "job"));
}

static const char *files_state(JsonObject *o) {
  const char *code = form_string(o, "code");
  return files_message(code && *code ? code : form_string(o, "state"));
}

/* Keep the numerator and denominator together even inside an RTL status.
 * The contents are formatted numbers, never service-provided text. */
static char *files_progress(JsonObject *job) {
  return g_strdup_printf("%s · \u2066%" G_GINT64_FORMAT " / %" G_GINT64_FORMAT "\u2069 · %s",
      files_state(job), jint(job, "completed"), jint(job, "count"), files_quality(jint(job, "quality")));
}

/* Keep unchanged rows and suffix buttons alive across polls for keyboard and
 * assistive technology users. Byte totals may be unknown until a retry. */
static void files_render(FileView *v, JsonArray *items) {
  guint count = items ? json_array_get_length(items) : 0;
  GtkWidget *child = gtk_widget_get_first_child(GTK_WIDGET(v->list));
  for (guint i = 0; i < count; i++) {
    JsonObject *o = json_array_get_object_element(items, i);
    const char *job = form_string(o, "job");
    g_autofree char *index = g_strdup_printf("%" G_GINT64_FORMAT, jint(o, "index"));
    const char *key = v->job ? index : job;
    if (!key || !*key) continue;
    while (child && g_strcmp0(key, g_object_get_data(G_OBJECT(child), "key"))) {
      GtkWidget *old = child;
      child = gtk_widget_get_next_sibling(child);
      gtk_list_box_remove(v->list, old);
    }
    if (!child) {
      child = adw_action_row_new();
      adw_preferences_row_set_use_markup(ADW_PREFERENCES_ROW(child), FALSE);
      adw_action_row_set_title_lines(ADW_ACTION_ROW(child), 2);
      g_object_set_data_full(G_OBJECT(child), "key", g_strdup(key), g_free);
      if (job) {
        g_object_set_data_full(G_OBJECT(child), "job", g_strdup(job), g_free);
        gtk_list_box_row_set_activatable(GTK_LIST_BOX_ROW(child), TRUE);
        adw_action_row_add_suffix(ADW_ACTION_ROW(child), gtk_image_new_from_icon_name("go-next-symbolic"));
      } else {
        GtkWidget *show = gtk_button_new_from_icon_name("folder-open-symbolic");
        gtk_widget_set_valign(show, GTK_ALIGN_CENTER);
        gtk_widget_add_css_class(show, "flat");
        set_hint(show, _("Show in Files"));
        g_signal_connect(show, "clicked", G_CALLBACK(files_reveal), v);
        g_object_set_data(G_OBJECT(child), "show", show);
        adw_action_row_add_suffix(ADW_ACTION_ROW(child), show);
      }
      gtk_list_box_append(v->list, child);
    }
    g_autofree char *title = NULL;
    g_autofree char *detail = NULL;
    if (v->job) {
      const char *song = files_text(o, "title");
      title = g_strdup_printf("%s. %s", index, *song ? song : files_text(o, "id"));
      GtkWidget *show = g_object_get_data(G_OBJECT(child), "show");
      const char *path = files_text(o, "path");
      gtk_widget_set_visible(show, *path && !strcmp(files_text(o, "state"), "completed"));
      g_object_set_data_full(G_OBJECT(show), "path", g_strdup(path), g_free);
      if (!strcmp(files_text(o, "state"), "running")) {
        gint64 total = jint(o, "total");
        g_autofree char *bytes = g_format_size(MAX(0, jint(o, "bytes")));
        g_autofree char *size = total > 0 ? g_format_size(total) : NULL;
        detail = g_strdup_printf("%s · \u2066%s%s%s\u2069", files_state(o), bytes, size ? " / " : "", size ? size : "");
      }
    } else {
      title = files_name(v, o);
      detail = files_progress(o);
    }
    adw_preferences_row_set_title(ADW_PREFERENCES_ROW(child), title);
    adw_action_row_set_subtitle(ADW_ACTION_ROW(child), detail ? detail : files_state(o));
    child = gtk_widget_get_next_sibling(child);
  }
  while (child) {
    GtkWidget *old = child;
    child = gtk_widget_get_next_sibling(child);
    gtk_list_box_remove(v->list, old);
  }
  gtk_widget_set_visible(v->empty, !v->job && !count);
}

static gboolean files_job(FileView *v, JsonArray *jobs, JsonArray *rows) {
  JsonObject *j = jobs && json_array_get_length(jobs) ? json_array_get_object_element(jobs, 0) : NULL;
  if (g_strcmp0(form_string(j, "job"), v->job)) return FALSE;
  const char *state = files_text(j, "state");
  gboolean active = !strcmp(state, "queued") || !strcmp(state, "running");
  gboolean retry = !strcmp(state, "canceled") || !strcmp(state, "failed");
  gint64 count = jint(j, "count");
  g_autofree char *name = files_name(v, j);
  g_autofree char *progress = files_progress(j);
  g_autofree char *summary = g_strdup_printf("%s\n%s\n%s", name, progress, files_text(j, "directory"));
  gtk_label_set_text(GTK_LABEL(v->summary), summary);
  gtk_widget_set_visible(v->cancel, active);
  gtk_widget_set_visible(v->retry, retry);
  gtk_widget_set_visible(v->remove, !active);
  gtk_widget_set_visible(gtk_widget_get_parent(v->prev), count > 100);
  if (count > 100) {
    g_autofree char *span = g_strdup_printf("\u2066%u–%" G_GINT64_FORMAT " / %" G_GINT64_FORMAT "\u2069",
        v->offset + 1, MIN(count, (gint64)v->offset + 100), count);
    gtk_label_set_text(GTK_LABEL(v->range), span);
  }
  gtk_widget_set_sensitive(v->prev, v->offset > 0);
  gtk_widget_set_sensitive(v->next, v->offset + 100 < count);
  files_render(v, rows);
  return TRUE;
}

static gboolean files_tick(gpointer data) {
  FileView *v = data;
  v->timer = 0;
  if (files_current(v)) files_poll(v);
  return G_SOURCE_REMOVE;
}

static void files_done(GObject *source, GAsyncResult *result, gpointer data) {
  (void)data;
  FileView *v = g_object_get_data(source, "files");
  FileCall *x = g_task_get_task_data(G_TASK(result));
  if (v->closed) return;
  if (!files_current(v) || task_is_stale(result)) {
    dialog_dismiss(v->dialog);
    return;
  }
  v->reading = FALSE;
  g_autoptr(JsonParser) parser = json_parser_new();
  JsonObject *reply = saved_parse(parser, x->reply);
  const char *status = files_text(reply, "status");
  const char *scope = form_string(reply, "scope");
  if (!strcmp(status, "listener") || (scope && v->scope && strcmp(v->scope, scope))) {
    dialog_dismiss(v->dialog);
    return;
  }
  if (v->pending) {
    files_send(v, g_steal_pointer(&v->pending));
    return;
  }
  if (!x->write && v->page != x->page) {
    files_poll(v); /* The user navigated while a status request was pending. */
    return;
  }
  gboolean ok = !strcmp(status, "ok") && scope && *scope;
  if (x->write) {
    v->busy = FALSE;
    gtk_widget_set_sensitive(v->content, TRUE);
    const char *id = form_string(reply, "job");
    /* An unreadable reply may follow a committed job. Do not offer the
     * draft again or automatically replay a command. Read the queue. */
    gboolean uncertain = !*status || (!strcmp(status, "ok") && (!ok || !id || !*id));
    if (ok && id && *id) {
      if (x->enqueue) {
        if (!APP->file_names) APP->file_names = g_hash_table_new_full(g_str_hash, g_str_equal, g_free, g_free);
        if (v->title && *v->title) g_hash_table_replace(APP->file_names, g_strdup(id), g_strdup(v->title));
        v->job = g_strdup(id);
        g_clear_pointer(&v->kind, g_free);
      } else if (x->remove) {
        if (APP->file_names) g_hash_table_remove(APP->file_names, id);
        g_clear_pointer(&v->job, g_free);
      }
    } else {
      if (uncertain) {
        files_notice(v, _("Check Downloads before trying again."));
        g_clear_pointer(&v->kind, g_free);
      } else {
        files_notice(v, files_message(status));
        if (v->kind) return;
      }
    }
    files_page(v);
    return;
  }

  if (!ok) {
    if (!strcmp(status, "invalid") && v->job && v->offset) {
      v->offset = 0;
      files_page(v);
      return;
    }
    if (!strcmp(status, "changed") && v->job) {
      files_back(NULL, v);
      return;
    }
    files_notice(v, _("Couldn’t refresh downloads."));
    gtk_widget_set_visible(v->refresh, TRUE);
    return;
  }
  if (!v->scope) v->scope = g_strdup(scope);
  if (v->kind) {
    gtk_widget_set_sensitive(v->submit, TRUE);
    return;
  }
  JsonArray *jobs = shelf_array(reply, "jobs");
  if (v->job) {
    if (!files_job(v, jobs, shelf_array(reply, "rows"))) { files_back(NULL, v); return; }
  } else {
    files_render(v, jobs);
  }
  /* A settled job has no more byte changes. The next local action or
   * navigation refreshes it without copying a long playlist every second. */
  for (guint i = 0; jobs && i < json_array_get_length(jobs); i++) {
    const char *state = files_text(json_array_get_object_element(jobs, i), "state");
    if (!strcmp(state, "queued") || !strcmp(state, "running")) {
      v->timer = g_timeout_add(1000, files_tick, v);
      break;
    }
  }
}

static void files_send(FileView *v, char *request) {
  files_stop(v);
  FileCall *x = g_new0(FileCall, 1);
  x->listener = g_strdup(v->listener);
  x->request = request;
  x->page = v->page;
  x->write = v->busy;
  x->enqueue = v->kind && x->write;
  x->remove = v->removing;
  GTask *task = g_task_new(v->dialog, NULL, files_done, NULL);
  task_for_listener(task);
  g_task_set_task_data(task, x, files_call_free);
  v->reading = TRUE;
  g_task_run_in_thread(task, files_worker);
  g_object_unref(task);
}

static void files_poll(FileView *v) {
  if (!files_current(v) || v->busy || v->reading) return;
  files_send(v, files_request(v, v->job ? "rows" : "list"));
}

static void files_refresh(GtkButton *button, gpointer data) {
  (void)button;
  FileView *v = data;
  files_notice(v, NULL);
  gtk_widget_set_visible(v->refresh, FALSE);
  files_poll(v);
}

static GtkBox *files_box(GtkBox *parent, GtkOrientation direction) {
  GtkBox *box = GTK_BOX(gtk_box_new(direction, 8));
  gtk_box_append(parent, GTK_WIDGET(box));
  return box;
}

static AdwSwitchRow *files_switch(AdwPreferencesGroup *group, const char *label) {
  AdwSwitchRow *row = ADW_SWITCH_ROW(adw_switch_row_new());
  adw_preferences_row_set_title(ADW_PREFERENCES_ROW(row), label);
  adw_preferences_group_add(group, GTK_WIDGET(row));
  return row;
}

static void files_folder_done(GObject *source, GAsyncResult *res, gpointer data) {
  g_autoptr(AdwDialog) dialog = data;
  FileView *v = g_object_get_data(G_OBJECT(dialog), "files");
  g_autoptr(GError) error = NULL;
  g_autoptr(GFile) folder = gtk_file_dialog_select_folder_finish(GTK_FILE_DIALOG(source), res, &error);
  if (!files_current(v) || !v->kind) return;
  gtk_widget_set_sensitive(v->content, TRUE);
  if (!folder && g_error_matches(error, GTK_DIALOG_ERROR, GTK_DIALOG_ERROR_DISMISSED)) return;
  g_autofree char *path = folder ? g_file_get_path(folder) : NULL;
  if (!path) { files_notice(v, _("Choose a writable download folder.")); return; }
  gtk_editable_set_text(GTK_EDITABLE(v->directory), path);
}

static void files_folder(GtkButton *button, gpointer data) {
  (void)button;
  FileView *v = data;
  if (!files_current(v) || !v->kind || v->busy || !gtk_widget_is_sensitive(v->content)) return;
  g_autoptr(GtkFileDialog) picker = gtk_file_dialog_new();
  gtk_file_dialog_set_title(picker, _("Download folder"));
  const char *path = gtk_editable_get_text(GTK_EDITABLE(v->directory));
  if (g_path_is_absolute(path)) {
    g_autoptr(GFile) folder = g_file_new_for_path(path);
    gtk_file_dialog_set_initial_folder(picker, folder);
  }
  gtk_widget_set_sensitive(v->content, FALSE);
  gtk_file_dialog_select_folder(picker, GTK_WINDOW(APP->win), NULL, files_folder_done, g_object_ref(v->dialog));
}

static void files_dir_changed(GtkEditable *entry, gpointer data) {
  FileView *v = data;
  if (g_path_is_absolute(gtk_editable_get_text(entry))) files_notice(v, NULL);
}

static void files_options(FileView *v) {
  AdwPreferencesGroup *g = ADW_PREFERENCES_GROUP(adw_preferences_group_new());
  gtk_box_append(GTK_BOX(v->content), GTK_WIDGET(g));
  gtk_box_prepend(GTK_BOX(v->content), impex_label(v->title, TRUE, FALSE));
  v->quality = ADW_COMBO_ROW(adw_combo_row_new());
  adw_preferences_row_set_title(ADW_PREFERENCES_ROW(v->quality), _("Download quality"));
  const char *names[4] = {files_quality(0), NULL, NULL, NULL};
  guint n = 1, level = 0;
  if (APP->can_hq) v->levels[n++] = 1;
  if (APP->can_hifi) v->levels[n++] = 2;
  for (guint i = 1; i < n; i++) {
    names[i] = files_quality(v->levels[i]);
    if (v->levels[i] == APP->quality) level = i;
  }
  g_autoptr(GtkStringList) choices = gtk_string_list_new(names);
  adw_combo_row_set_model(v->quality, G_LIST_MODEL(choices));
  adw_combo_row_set_selected(v->quality, level);
  adw_preferences_group_add(g, GTK_WIDGET(v->quality));
  v->directory = ADW_ENTRY_ROW(adw_entry_row_new());
  adw_preferences_row_set_title(ADW_PREFERENCES_ROW(v->directory), _("Download folder"));
  char *dir = DZDownloadDir();
  gtk_editable_set_text(GTK_EDITABLE(v->directory), dir ? dir : "");
  if (dir) DZFree(dir);
  GtkWidget *browse = gtk_button_new_from_icon_name("folder-open-symbolic");
  gtk_widget_set_valign(browse, GTK_ALIGN_CENTER);
  gtk_widget_add_css_class(browse, "flat");
  set_hint(browse, _("Download folder"));
  adw_entry_row_add_suffix(v->directory, browse);
  g_signal_connect(browse, "clicked", G_CALLBACK(files_folder), v);
  g_signal_connect(v->directory, "changed", G_CALLBACK(files_dir_changed), v);
  adw_preferences_group_add(g, GTK_WIDGET(v->directory));
  v->group = files_switch(g, _("Artist and album folders"));
  v->tags = files_switch(g, _("Fetch extra tags"));
  v->lyrics = files_switch(g, _("Embed lyrics"));
  v->replace = files_switch(g, _("Replace existing files"));
  adw_action_row_set_subtitle(ADW_ACTION_ROW(v->tags), _("Album artist, disc, genre and ISRC when available."));
  adw_action_row_set_subtitle(ADW_ACTION_ROW(v->replace), _("Off keeps existing files, including their quality and tags."));
  v->submit = files_button(v, _("Download"), "enqueue");
  gtk_widget_set_sensitive(v->submit, FALSE);
  gtk_widget_add_css_class(v->submit, "suggested-action");
  gtk_widget_set_halign(v->submit, GTK_ALIGN_END);
  gtk_box_append(GTK_BOX(v->content), v->submit);
}

static void files_pager(FileView *v) {
  v->summary = impex_label("", FALSE, FALSE);
  gtk_box_append(GTK_BOX(v->content), v->summary);
  GtkBox *tools = files_box(GTK_BOX(v->content), GTK_ORIENTATION_HORIZONTAL);
  v->cancel = files_button(v, _("Cancel download"), "cancel");
  v->retry = files_button(v, _("Retry"), "retry");
  v->remove = files_button(v, _("Remove from queue"), "remove");
  GtkWidget *buttons[] = {v->cancel, v->retry, v->remove};
  for (guint i = 0; i < G_N_ELEMENTS(buttons); i++) {
    GtkLabel *label = GTK_LABEL(gtk_button_get_child(GTK_BUTTON(buttons[i])));
    gtk_label_set_wrap(label, TRUE);
    gtk_label_set_wrap_mode(label, PANGO_WRAP_WORD);
    gtk_widget_set_visible(buttons[i], FALSE);
    gtk_box_append(tools, buttons[i]);
  }
  GtkBox *nav = files_box(GTK_BOX(v->content), GTK_ORIENTATION_HORIZONTAL);
  v->prev = gtk_button_new_from_icon_name("go-previous-symbolic");
  v->next = gtk_button_new_from_icon_name("go-next-symbolic");
  set_hint(v->prev, _("Previous page"));
  set_hint(v->next, _("Next page"));
  v->range = gtk_label_new("");
  gtk_widget_set_hexpand(v->range, TRUE);
  gtk_box_append(nav, v->prev);
  gtk_box_append(nav, v->range);
  gtk_box_append(nav, v->next);
  gtk_widget_set_visible(GTK_WIDGET(nav), FALSE);
  g_signal_connect(v->prev, "clicked", G_CALLBACK(files_move), v);
  g_signal_connect(v->next, "clicked", G_CALLBACK(files_move), v);
}

static void files_page(FileView *v) {
  files_stop(v);
  v->page++;
  v->offset = 0;
  if (v->content) gtk_box_remove(v->body, v->content);
  v->content = GTK_WIDGET(files_box(v->body, GTK_ORIENTATION_VERTICAL));
  gtk_widget_set_visible(v->back, v->job != NULL);
  adw_dialog_set_title(v->dialog, v->kind ? _("Download") : _("Downloads"));
  gtk_widget_set_visible(v->refresh, FALSE);
  if (v->kind) {
    files_options(v);
  } else {
    if (v->job) files_pager(v);
    v->empty = impex_label(_("Choose Download on a track, album or playlist."), FALSE, TRUE);
    gtk_widget_set_visible(v->empty, FALSE);
    gtk_box_append(GTK_BOX(v->content), v->empty);
    v->list = GTK_LIST_BOX(gtk_list_box_new());
    gtk_list_box_set_selection_mode(v->list, GTK_SELECTION_NONE);
    gtk_widget_add_css_class(GTK_WIDGET(v->list), "boxed-list");
    g_signal_connect(v->list, "row-activated", G_CALLBACK(files_enter), v);
    gtk_box_append(GTK_BOX(v->content), GTK_WIDGET(v->list));
  }
  files_poll(v);
}

static void files_open(App *a, const char *kind, const char *id, const char *title) {
  if (!a || !can_write_library(a) || a->files_dialog) return;
  if (kind && !a->premium) { toast(a, _("Downloads require Deezer Premium")); return; }
  FileView *v = g_new0(FileView, 1);
  v->listener = g_strdup(a->listener_key);
  v->kind = g_strdup(kind);
  v->id = g_strdup(id);
  v->title = g_strdup(title && *title ? title : id);
  v->dialog = adw_dialog_new();
  g_set_weak_pointer(&a->files_dialog, v->dialog);
  g_object_set_data_full(G_OBJECT(v->dialog), "files", v, files_free);
  g_signal_connect(v->dialog, "closed", G_CALLBACK(files_closed), v);
  adw_dialog_set_content_width(v->dialog, 520);
  adw_dialog_set_content_height(v->dialog, 580);
  AdwToolbarView *tv = ADW_TOOLBAR_VIEW(adw_toolbar_view_new());
  AdwHeaderBar *header = ADW_HEADER_BAR(adw_header_bar_new());
  v->back = gtk_button_new_from_icon_name("go-previous-symbolic");
  set_hint(v->back, _("Downloads"));
  g_signal_connect(v->back, "clicked", G_CALLBACK(files_back), v);
  adw_header_bar_pack_start(header, v->back);
  adw_toolbar_view_add_top_bar(tv, GTK_WIDGET(header));
  GtkWidget *scroll = gtk_scrolled_window_new();
  gtk_scrolled_window_set_policy(GTK_SCROLLED_WINDOW(scroll), GTK_POLICY_NEVER, GTK_POLICY_AUTOMATIC);
  v->body = GTK_BOX(gtk_box_new(GTK_ORIENTATION_VERTICAL, 12));
  gtk_widget_set_margin_start(GTK_WIDGET(v->body), 16);
  gtk_widget_set_margin_end(GTK_WIDGET(v->body), 16);
  gtk_widget_set_margin_top(GTK_WIDGET(v->body), 12);
  gtk_widget_set_margin_bottom(GTK_WIDGET(v->body), 18);
  v->notice = impex_label("", FALSE, FALSE);
  v->refresh = gtk_button_new_with_label(_("Retry"));
  g_signal_connect(v->refresh, "clicked", G_CALLBACK(files_refresh), v);
  gtk_box_append(v->body, v->notice);
  gtk_box_append(v->body, v->refresh);
  gtk_widget_set_visible(v->notice, FALSE);
  gtk_widget_set_visible(v->refresh, FALSE);
  gtk_scrolled_window_set_child(GTK_SCROLLED_WINDOW(scroll), GTK_WIDGET(v->body));
  adw_toolbar_view_set_content(tv, scroll);
  adw_dialog_set_child(v->dialog, GTK_WIDGET(tv));
  files_page(v);
  dialog_present(v->dialog, GTK_WIDGET(a->win));
}

static void files_menu(GSimpleAction *action, GVariant *param, gpointer data) {
  (void)action; (void)param; (void)data;
  files_open(APP, NULL, NULL, NULL);
}
