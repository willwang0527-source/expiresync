// ── Tab navigation ─────────────────────────────────────────────────────────
document.querySelectorAll('.tab').forEach(tab => {
    tab.addEventListener('click', e => {
        e.preventDefault();
        document.querySelectorAll('.tab').forEach(t => t.classList.remove('active'));
        document.querySelectorAll('.page').forEach(p => p.classList.remove('active'));
        tab.classList.add('active');
        document.getElementById(tab.dataset.tab).classList.add('active');
        if (tab.dataset.tab === 'files') loadFiles();
        if (tab.dataset.tab === 'config') loadConfig();
    });
});

// ── Dashboard polling ──────────────────────────────────────────────────────
let statusInterval;
function startStatusPolling() {
    fetchStatus();
    statusInterval = setInterval(fetchStatus, 2000);
}

async function fetchStatus() {
    try {
        const res = await fetch('/api/status');
        const data = await res.json();
        updateDashboard(data);
    } catch(e) { console.error('status fetch error', e); }
}

function updateDashboard(data) {
    // Badge
    const badge = document.getElementById('status-badge');
    badge.textContent = data.status;
    badge.className = 'badge badge-' + data.status;

    // Stats
    document.getElementById('stat-backed').textContent = data.stats.backed_up.toLocaleString();
    document.getElementById('stat-deleted').textContent = data.stats.deleted.toLocaleString();

    if (data.last_run) {
        document.getElementById('stat-lastrun').textContent = new Date(data.last_run.end_time).toLocaleString();
        document.getElementById('stat-duration').textContent = data.last_run.duration;
        document.getElementById('last-run-detail').innerHTML =
            `<strong>Last Run:</strong> Uploaded ${data.last_run.uploaded_files} files (${humanSize(data.last_run.uploaded_bytes)}) | ` +
            `Deleted ${data.last_run.deleted_files} | Failed ${data.last_run.failed_files} | Skipped ${data.last_run.skipped_files}`;
    }

    // Progress
    const ps = document.getElementById('progress-section');
    if (data.status === 'running' && data.progress) {
        ps.style.display = 'block';
        document.getElementById('progress-file').textContent = data.progress.current_file || 'Scanning...';
        const pct = data.progress.percent || 0;
        document.getElementById('progress-fill').style.width = pct.toFixed(1) + '%';
        let detail = '';
        if (data.progress.parts_total > 0) {
            detail = `Part ${data.progress.parts_done}/${data.progress.parts_total} | ${pct.toFixed(1)}%`;
            if (data.progress.speed_mbps > 0) detail += ` | ${data.progress.speed_mbps.toFixed(1)} MB/s`;
        } else if (data.progress.file_size > 0) {
            detail = `Size: ${humanSize(data.progress.file_size)}`;
        }
        document.getElementById('progress-detail').textContent = detail;
    } else if (data.status === 'running') {
        ps.style.display = 'block';
        document.getElementById('progress-file').textContent = 'Running...';
        document.getElementById('progress-fill').style.width = '0%';
        document.getElementById('progress-detail').textContent = '';
    } else {
        ps.style.display = 'none';
    }

    // Buttons
    document.getElementById('btn-run').disabled = data.status === 'running';
    document.getElementById('btn-stop').disabled = data.status !== 'running';
    document.getElementById('btn-dryrun').disabled = data.status === 'running';

    const pauseBtn = document.getElementById('btn-pause');
    if (data.paused) {
        pauseBtn.innerHTML = '&#9654; Resume Schedule';
        pauseBtn.className = 'btn btn-primary';
    } else {
        pauseBtn.innerHTML = '&#9208; Pause Schedule';
        pauseBtn.className = 'btn btn-warning';
    }
}

// ── Actions ────────────────────────────────────────────────────────────────
async function triggerRun() {
    await fetch('/api/run', { method: 'POST' });
    fetchStatus();
}

async function triggerStop() {
    await fetch('/api/stop', { method: 'POST' });
    fetchStatus();
}

async function triggerDryRun() {
    document.getElementById('btn-dryrun').disabled = true;
    try {
        const res = await fetch('/api/dry-run', { method: 'POST' });
        const data = await res.json();
        // Switch to files tab and show dry-run results
        showDryRunResults(data);
    } finally {
        document.getElementById('btn-dryrun').disabled = false;
    }
}

function showDryRunResults(data) {
    document.querySelectorAll('.tab').forEach(t => t.classList.remove('active'));
    document.querySelectorAll('.page').forEach(p => p.classList.remove('active'));
    document.querySelector('[data-tab="files"]').classList.add('active');
    document.getElementById('files').classList.add('active');

    const tbody = document.getElementById('files-body');
    tbody.innerHTML = '';
    if (data.files) {
        data.files.forEach(f => {
            const tr = document.createElement('tr');
            tr.innerHTML = `
                <td>${escHtml(f.path)}</td>
                <td>${escHtml(f.key)}</td>
                <td>${f.size_human}</td>
                <td>${f.time_field}=${new Date(f.file_time).toLocaleDateString()}</td>
                <td>${f.will_delete ? '🗑 Will Delete' : 'Keep'}</td>
            `;
            tbody.appendChild(tr);
        });
    }
    document.getElementById('files-page-info').textContent =
        `Dry-Run: ${data.total_files} files | ${humanSize(data.total_size)} | Will delete: ${data.will_delete}`;
}

async function triggerPause() {
    await fetch('/api/pause', { method: 'POST' });
    fetchStatus();
}

// ── Files page ─────────────────────────────────────────────────────────────
let currentPage = 1;

async function loadFiles() {
    try {
        const res = await fetch(`/api/files?page=${currentPage}&limit=50`);
        const data = await res.json();
        renderFiles(data);
    } catch(e) { console.error('files fetch error', e); }
}

function renderFiles(data) {
    const tbody = document.getElementById('files-body');
    tbody.innerHTML = '';
    if (data.files) {
        data.files.forEach(f => {
            const tr = document.createElement('tr');
            tr.innerHTML = `
                <td>${escHtml(f.source_path)}</td>
                <td>${escHtml(f.tos_key)}</td>
                <td>${humanSize(f.file_size)}</td>
                <td>${new Date(f.backed_at * 1000).toLocaleString()}</td>
                <td>${f.deleted ? '🗑 Deleted' : '✓ Backed Up'}</td>
            `;
            tbody.appendChild(tr);
        });
    }
    document.getElementById('files-page-info').textContent =
        `Page ${data.page} of ${Math.ceil(data.total / data.limit)} (${data.total} records)`;
}

function filesPage(delta) {
    currentPage = Math.max(1, currentPage + delta);
    loadFiles();
}

// ── Config page ────────────────────────────────────────────────────────────
async function loadConfig() {
    try {
        const res = await fetch('/api/config');
        const data = await res.json();
        document.getElementById('config-content').textContent = JSON.stringify(data, null, 2);
    } catch(e) { console.error('config fetch error', e); }
}

// ── Logs page (SSE) ────────────────────────────────────────────────────────
let logSource;
function startLogStream() {
    logSource = new EventSource('/api/logs');
    logSource.onmessage = function(event) {
        const container = document.getElementById('log-container');
        const line = document.createElement('div');
        line.className = 'log-line ' + getLogLevel(event.data);
        line.textContent = event.data;
        container.appendChild(line);

        // Keep max 500 lines
        while (container.children.length > 500) {
            container.removeChild(container.firstChild);
        }

        if (document.getElementById('log-autoscroll').checked) {
            container.scrollTop = container.scrollHeight;
        }
    };
}

function getLogLevel(text) {
    if (text.includes('"level":"ERROR"') || text.includes('level=ERROR')) return 'log-line-error';
    if (text.includes('"level":"WARN"') || text.includes('level=WARN')) return 'log-line-warn';
    return 'log-line-info';
}

function clearLogs() {
    document.getElementById('log-container').innerHTML = '';
}

// ── Helpers ────────────────────────────────────────────────────────────────
function humanSize(bytes) {
    if (bytes >= 1073741824) return (bytes / 1073741824).toFixed(2) + ' GB';
    if (bytes >= 1048576) return (bytes / 1048576).toFixed(1) + ' MB';
    if (bytes >= 1024) return (bytes / 1024).toFixed(1) + ' KB';
    return bytes + ' B';
}

function escHtml(s) {
    const div = document.createElement('div');
    div.textContent = s;
    return div.innerHTML;
}

// ── Init ───────────────────────────────────────────────────────────────────
startStatusPolling();
startLogStream();
