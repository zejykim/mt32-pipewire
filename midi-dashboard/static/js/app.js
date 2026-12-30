const { createApp, ref, computed, onMounted, nextTick } = Vue;

createApp({
  setup() {
    const activeTab = ref('midi');
    const tabs = [
      { id: 'midi', name: 'MIDI 제어', icon: 'sliders' },
      { id: 'assets', name: '사운드폰트 & ROM', icon: 'disc' },
      { id: 'services', name: '시스템 정보', icon: 'info' },
    ];

    const engineOptions = [
      { id: 'fluidsynth', label: 'FluidSynth', desc: 'SoundFont (.sf2) GM/GS', icon: 'disc' },
      { id: 'mt32', label: 'MT-32', desc: 'Munt MT-32 / CM-32L', icon: 'piano' },
      { id: 'both', label: 'MT-32 + SF2', desc: '두 신디사이저 동시 구동', icon: 'layers' },
      { id: 'standby', label: '대기', desc: '신디사이저 중지 (유지)', icon: 'power' },
    ];

    const engineLabel = (id) => {
      switch (id) {
        case 'fluidsynth': return 'FluidSynth';
        case 'mt32': return 'MT-32';
        case 'both': return 'MT-32 + SF2';
        case 'standby': return '대기 중';
        default: return id || '대기 중';
      }
    };

    // Theme (System -> Light -> Dark), synced with music-dashboard preference fallback
    const themeMode = ref(
      localStorage.getItem('midi_dashboard_theme') ||
      localStorage.getItem('musicbox_theme') ||
      'system'
    );
    const getAccentHexColor = () => {
      try {
        const raw = getComputedStyle(document.documentElement).getPropertyValue('--hb-accent').trim();
        if (/^#[0-9a-fA-F]{6}$/.test(raw)) return raw;
        const shortHex = raw.match(/^#([0-9a-fA-F])([0-9a-fA-F])([0-9a-fA-F])$/);
        if (shortHex) return `#${shortHex[1]}${shortHex[1]}${shortHex[2]}${shortHex[2]}${shortHex[3]}${shortHex[3]}`;
        const rgb = raw.match(/^rgba?\(\s*(\d+)\s*,\s*(\d+)\s*,\s*(\d+)/);
        if (rgb) {
          const toHex = (n) => Math.max(0, Math.min(255, Number(n))).toString(16).padStart(2, '0');
          return `#${toHex(rgb[1])}${toHex(rgb[2])}${toHex(rgb[3])}`;
        }
      } catch (e) {}
      return '';
    };

    let lastAppliedFaviconKey = '';
    const applyFavicon = () => {
      const ver = appVersion.value || '1.2.1';
      const bg = getAccentHexColor();
      const key = `${ver}:${bg}`;
      if (lastAppliedFaviconKey === key) return;
      lastAppliedFaviconKey = key;
      const params = new URLSearchParams();
      params.set('v', ver);
      if (bg) params.set('bg', bg);
      const href = `/api/system/favicon?${params.toString()}`;
      const iconEl = document.getElementById('app-favicon');
      const shortcutEl = document.getElementById('app-shortcut-favicon');
      if (iconEl) {
        iconEl.setAttribute('type', 'image/svg+xml');
        iconEl.setAttribute('href', href);
      }
      if (shortcutEl) {
        shortcutEl.setAttribute('type', 'image/svg+xml');
        shortcutEl.setAttribute('href', href);
      }
    };

    const applyTheme = (mode) => {
      const target = ['system', 'light', 'dark'].includes(mode) ? mode : 'system';
      themeMode.value = target;
      localStorage.setItem('midi_dashboard_theme', target);
      const isLight = target === 'light' || (
        target === 'system' &&
        window.matchMedia &&
        window.matchMedia('(prefers-color-scheme: light)').matches
      );
      document.documentElement.classList.toggle('light-mode', !!isLight);
      applyFavicon();
    };
    const themeIcon = computed(() => {
      if (themeMode.value === 'light') return 'sun';
      if (themeMode.value === 'dark') return 'moon';
      return 'monitor';
    });
    const themeTitle = computed(() => {
      if (themeMode.value === 'light') return '테마: 라이트 모드 (클릭 시 다크 모드)';
      if (themeMode.value === 'dark') return '테마: 다크 모드 (클릭 시 시스템 설정)';
      return '테마: 시스템 설정 따름 (클릭 시 라이트 모드)';
    });
    const cycleTheme = () => {
      const order = ['system', 'light', 'dark'];
      const next = order[(order.indexOf(themeMode.value) + 1) % order.length];
      applyTheme(next);
      refreshIcons();
    };

    // Lucide icon helper (matching music-dashboard to avoid Vue VDOM conflicts)
    const iconSvgCache = {};
    let isRenderingIcons = false;
    const toLucidePascal = (name) =>
      String(name || '').replace(/(\w)(\w*)(_|-|\s*)/g, (_, a, b) => a.toUpperCase() + b.toLowerCase());

    const renderLucideSafely = () => {
      if (!window.lucide || isRenderingIcons) return;
      isRenderingIcons = true;
      try {
        document.querySelectorAll('i[data-lucide]').forEach((el) => {
          const iconName = el.getAttribute('data-lucide');
          if (!iconName) return;
          if (el.getAttribute('data-rendered-icon') === iconName && el.querySelector('svg')) {
            return;
          }
          let svgHtml = iconSvgCache[iconName];
          if (!svgHtml) {
            const pascal = toLucidePascal(iconName);
            const iconDef = (window.lucide.icons && window.lucide.icons[pascal]) || window.lucide[pascal];
            if (iconDef && typeof window.lucide.createElement === 'function') {
              try {
                const svg = window.lucide.createElement(iconDef);
                if (svg) {
                  svg.setAttribute('width', '100%');
                  svg.setAttribute('height', '100%');
                  svg.setAttribute('class', `lucide lucide-${iconName}`);
                  svgHtml = svg.outerHTML;
                  iconSvgCache[iconName] = svgHtml;
                }
              } catch (e) {
                console.warn('Lucide render error:', iconName, e);
              }
            }
          }
          if (svgHtml) {
            el.innerHTML = svgHtml;
            el.setAttribute('data-rendered-icon', iconName);
          }
        });
      } finally {
        isRenderingIcons = false;
      }
    };

    const refreshIcons = () => {
      nextTick(() => renderLucideSafely());
    };

    // Reactive state
    const status = ref({
      engine: 'standby',
      soundfont: '',
      volume: 0,
      muted: false,
      sink: 'PipeWire',
      ip: 'Offline',
      roms_ready: false,
      midi_enabled: false,
      last_engine: 'fluidsynth',
      auto_connect: false,
      panel_installed: false,
      panel_enabled: false,
      panel_active: false,
      uart_installed: false,
      uart_enabled: false,
      uart_active: false,
      uart_device_present: false,
    });
    const sinks = ref([]);
    const sf2Files = ref([]);
    const romFiles = ref([]);
    const romSets = ref([]);
    const midiFiles = ref([]);
    const playback = ref({ playing: false, file: '', port: '' });
    const midiPorts = ref({ inputs: [], outputs: [] });
    const hatConfig = ref({});
    const appVersion = ref('1.2.1');
    const appPort = ref(8080);
    const portInput = ref(8080);
    const portInitialized = ref(false);
    const portLoading = ref(false);
    const hostname = ref('mt32-pipewire');
    const mockMode = ref(false);
    const selectedSF2 = ref('');
    const selectedROMSet = ref('');
    const selectedMidiPort = ref('14:0');
    const showPowerModal = ref(false);
    const powerLoading = ref(false);
    const licenseTab = ref('summary');
    const licenses = ref({ filename: 'THIRD_PARTY_LICENSES.md', groups: [], full_text: '' });
    const updateInfo = ref({
      current_version: '',
      latest_version: '',
      latest_tag: '',
      update_available: false,
      supported: true,
      arch: '',
      installed_packages: [],
      can_apply: false,
      release_url: '',
      release_notes: '',
      error: '',
    });
    const updateJob = ref({ state: 'idle', message: '', log_tail: '' });
    const updateChecking = ref(false);
    const updateApplying = ref(false);
    const updateReconnecting = ref(false);
    let updatePollTimer = null;
    const musicDashboard = ref({ active: false, port: 0 });
    const musicDashboardUrl = computed(() => {
      const p = Number(musicDashboard.value.port || 0);
      const proto = window.location.protocol || 'http:';
      const host = window.location.hostname;
      if (!p || (proto === 'http:' && p === 80) || (proto === 'https:' && p === 443)) {
        return `${proto}//${host}/`;
      }
      return `${proto}//${host}:${p}/`;
    });

    const adminAuthenticated = ref(false);
    const adminDefaultPassword = ref(true);
    const showAdminLoginModal = ref(false);
    const adminLoginPassword = ref('');
    const adminLoginError = ref('');
    const adminLoginLoading = ref(false);
    const pendingAdminAction = ref(null);
    const adminCurPassInput = ref('');
    const adminNewPassInput = ref('');
    const adminConfirmPassInput = ref('');
    const adminPassChangeLoading = ref(false);
    const adminPassChangeError = ref('');
    const adminPassChangeSuccess = ref('');

    const midiPlayPorts = computed(() => {
      const opts = [{ value: '14:0', label: '자동 (14:0 · OLED 연동)' }];
      (midiPorts.value.outputs || []).forEach((p) => {
        if (String(p.name || '').includes('GM Emulation')) {
          opts.push({
            value: `${p.client}:${p.port}`,
            label: `MT-32 GM Emulation (${p.client}:${p.port})`,
          });
        }
      });
      return opts;
    });

    const busy = ref({
      engine: false,
      sf2: false,
      rom: false,
      midi_play: false,
      upload_midi: false,
      upload_sf2: false,
      upload_rom: false,
      service_midi: false,
      service_panel: false,
      service_uart: false,
    });

    const toast = ref({ message: '', type: 'ok' });
    let toastTimer = null;
    const showToast = (message, type = 'ok') => {
      toast.value = { message, type };
      refreshIcons();
      if (toastTimer) clearTimeout(toastTimer);
      toastTimer = setTimeout(() => {
        toast.value = { message: '', type: 'ok' };
      }, 3500);
    };

    let lastVolumeChangeTime = 0;
    let volumeTimeout = null;

    const applySnapshot = (data) => {
      if (!data || !data.status) return;
      const nextStatus = { ...data.status };
      if (Date.now() - lastVolumeChangeTime < 1500) {
        nextStatus.volume = status.value.volume;
      }
      status.value = nextStatus;
      sinks.value = Array.isArray(data.sinks) ? data.sinks : [];
      sf2Files.value = Array.isArray(data.sf2_files) ? data.sf2_files : [];
      romFiles.value = Array.isArray(data.rom_files) ? data.rom_files : [];
      romSets.value = Array.isArray(data.rom_sets) ? data.rom_sets : [];
      midiFiles.value = Array.isArray(data.midi_files) ? data.midi_files : [];
      playback.value = data.playback || { playing: false, file: '', port: '' };
      midiPorts.value = data.midi_ports || { inputs: [], outputs: [] };
      hatConfig.value = data.hat_config || {};
      appVersion.value = data.app_version || appVersion.value;
      if (data.app_port) {
        appPort.value = data.app_port;
        if (!portInitialized.value) {
          portInput.value = data.app_port;
          portInitialized.value = true;
        }
      }
      hostname.value = data.hostname || hostname.value;
      mockMode.value = !!data.mock_mode;
      musicDashboard.value = {
        active: !!data.music_dashboard_active,
        port: Number(data.music_dashboard_port || 0),
      };

      if (!selectedSF2.value || !sf2Files.value.some((f) => f.name === selectedSF2.value)) {
        selectedSF2.value = nextStatus.soundfont || (sf2Files.value[0]?.name ?? '');
      }
      if (!selectedROMSet.value || !romSets.value.some((r) => r.id === selectedROMSet.value)) {
        const activeSet = romSets.value.find((r) => r.active);
        selectedROMSet.value = nextStatus.rom_set || (activeSet?.id ?? romSets.value[0]?.id ?? '');
      }
      refreshIcons();
    };

    const apiRequest = async (url, options = {}) => {
      const res = await fetch(url, options);
      let data = null;
      try {
        data = await res.json();
      } catch (_) {}
      if (!res.ok) {
        if (res.status === 401 && !String(url).startsWith('/api/auth/')) {
          adminAuthenticated.value = false;
          if (activeTab.value === 'assets' || activeTab.value === 'services') {
            activeTab.value = 'midi';
          }
          openAdminLoginModal();
        }
        const msg = (data && data.detail) || `요청 실패 (${res.status})`;
        throw new Error(msg);
      }
      return data;
    };

    const fetchAuthStatus = async () => {
      try {
        const data = await fetch('/api/auth/status').then((r) => r.json());
        adminAuthenticated.value = !!data.authenticated;
        adminDefaultPassword.value = !!data.default_password;
        refreshIcons();
      } catch (err) {
        console.warn('Failed to fetch auth status:', err);
      }
    };

    const openAdminLoginModal = () => {
      adminLoginPassword.value = '';
      adminLoginError.value = '';
      showAdminLoginModal.value = true;
      refreshIcons();
      nextTick(() => {
        const el = document.getElementById('admin-login-password-input');
        if (el) el.focus();
      });
    };

    const closeAdminLoginModal = () => {
      showAdminLoginModal.value = false;
      adminLoginPassword.value = '';
      adminLoginError.value = '';
      pendingAdminAction.value = null;
    };

    const submitAdminLogin = async () => {
      if (!adminLoginPassword.value) return;
      adminLoginLoading.value = true;
      adminLoginError.value = '';
      try {
        const data = await apiRequest('/api/auth/login', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ password: adminLoginPassword.value }),
        });
        adminAuthenticated.value = !!data.authenticated;
        adminDefaultPassword.value = !!data.default_password;
        const pending = pendingAdminAction.value;
        showAdminLoginModal.value = false;
        adminLoginPassword.value = '';
        pendingAdminAction.value = null;
        if (pending && pending.type === 'tab') {
          activeTab.value = pending.tabId;
          if (pending.tabId === 'services') {
            fetchUpdateInfo(false);
          }
        } else if (pending && pending.type === 'power') {
          showPowerModal.value = true;
        }
        refreshIcons();
      } catch (err) {
        adminLoginError.value = err.message || '인증에 실패했습니다.';
      } finally {
        adminLoginLoading.value = false;
      }
    };

    const logoutAdmin = async () => {
      try {
        const data = await apiRequest('/api/auth/logout', { method: 'POST' });
        adminAuthenticated.value = !!data.authenticated;
        adminDefaultPassword.value = !!data.default_password;
      } catch (_) {
        adminAuthenticated.value = false;
      }
      if (activeTab.value === 'assets' || activeTab.value === 'services') {
        activeTab.value = 'midi';
      }
      showPowerModal.value = false;
      showToast('관리자 메뉴가 잠겼습니다.');
      refreshIcons();
    };

    const submitAdminPasswordChange = async () => {
      adminPassChangeError.value = '';
      adminPassChangeSuccess.value = '';
      if (adminNewPassInput.value.length < 4 || adminNewPassInput.value.length > 128) {
        adminPassChangeError.value = '새 암호는 4~128자 사이여야 합니다.';
        return;
      }
      if (adminNewPassInput.value !== adminConfirmPassInput.value) {
        adminPassChangeError.value = '새 암호 확인이 일치하지 않습니다.';
        return;
      }
      adminPassChangeLoading.value = true;
      try {
        await apiRequest('/api/auth/password', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({
            current_password: adminCurPassInput.value,
            new_password: adminNewPassInput.value,
          }),
        });
        adminDefaultPassword.value = false;
        adminCurPassInput.value = '';
        adminNewPassInput.value = '';
        adminConfirmPassInput.value = '';
        adminPassChangeSuccess.value = '관리자 암호가 변경되었습니다.';
      } catch (err) {
        adminPassChangeError.value = err.message || '암호 변경에 실패했습니다.';
      } finally {
        adminPassChangeLoading.value = false;
      }
    };

    const fetchStatus = async () => {
      try {
        const data = await apiRequest('/api/status');
        applySnapshot(data);
      } catch (err) {
        console.error('Failed to fetch status:', err);
      }
    };

    const selectTab = (tabId) => {
      if ((tabId === 'assets' || tabId === 'services') && !adminAuthenticated.value) {
        pendingAdminAction.value = { type: 'tab', tabId };
        openAdminLoginModal();
        return;
      }
      activeTab.value = tabId;
      if (tabId === 'services' && adminAuthenticated.value) {
        fetchUpdateInfo(false);
      }
      refreshIcons();
    };

    const setEngine = async (engine) => {
      busy.value.engine = true;
      try {
        const data = await apiRequest('/api/engine', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ engine }),
        });
        applySnapshot(data);
        showToast(`엔진이 '${engineLabel(engine)}'로 전환되었습니다.`);
      } catch (err) {
        showToast(err.message, 'error');
      } finally {
        busy.value.engine = false;
      }
    };

    const toggleService = async (name, enabled) => {
      const key = `service_${name}`;
      busy.value[key] = true;
      try {
        const data = await apiRequest(`/api/services/${encodeURIComponent(name)}`, {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ enabled }),
        });
        applySnapshot(data);
        const labels = { midi: 'MIDI 구동', panel: 'HAT OLED 패널', uart: 'HAT UART MIDI' };
        if (name === 'midi') {
          showToast(
            enabled
              ? 'MIDI 구동 켜짐 (이전 엔진 및 HAT 설정 복구)'
              : 'MIDI 구동 꺼짐 (HAT 패널·UART 함께 중지, 재부팅 후 유지)'
          );
        } else {
          showToast(`${labels[name] || name}: ${enabled ? '켜짐' : '꺼짐'} (재부팅 후 유지)`);
        }
      } catch (err) {
        showToast(err.message, 'error');
      } finally {
        busy.value[key] = false;
      }
    };

    const sendVolume = async (payload) => {
      try {
        const data = await apiRequest('/api/volume', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(payload),
        });
        applySnapshot(data);
      } catch (err) {
        showToast(err.message, 'error');
      }
    };

    const onVolumeInput = () => {
      lastVolumeChangeTime = Date.now();
      if (volumeTimeout) clearTimeout(volumeTimeout);
      volumeTimeout = setTimeout(() => {
        sendVolume({ volume: status.value.volume });
      }, 150);
    };

    const applyVolume = () => {
      lastVolumeChangeTime = Date.now();
      if (volumeTimeout) clearTimeout(volumeTimeout);
      sendVolume({ volume: status.value.volume });
    };

    const setPresetVolume = (val) => {
      status.value.volume = val;
      lastVolumeChangeTime = Date.now();
      sendVolume({ volume: val });
    };

    const toggleMute = () => {
      sendVolume({ action: 'toggle' });
    };

    const setDefaultSink = async (id) => {
      try {
        const data = await apiRequest('/api/sink', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ id }),
        });
        applySnapshot(data);
        showToast('기본 출력 장치가 변경되었습니다.');
      } catch (err) {
        showToast(err.message, 'error');
      }
    };

    const selectSF2File = async (name, activate = true) => {
      if (!name) return;
      busy.value.sf2 = true;
      try {
        const data = await apiRequest('/api/sf2/select', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ name, activate }),
        });
        applySnapshot(data);
        selectedSF2.value = name;
        showToast(`사운드폰트 '${name}' 적용 완료`);
      } catch (err) {
        showToast(err.message, 'error');
      } finally {
        busy.value.sf2 = false;
      }
    };

    const deleteSF2File = async (name) => {
      if (!confirm(`'${name}' 사운드폰트 파일을 삭제할까요?`)) return;
      busy.value.sf2 = true;
      try {
        await apiRequest(`/api/sf2/${encodeURIComponent(name)}`, { method: 'DELETE' });
        await fetchStatus();
        showToast(`'${name}' 삭제 완료`);
      } catch (err) {
        showToast(err.message, 'error');
      } finally {
        busy.value.sf2 = false;
      }
    };

    const deleteSF2Cfg = async (cfgName) => {
      if (!cfgName) return;
      if (!confirm(`'${cfgName}' 설정 파일을 삭제할까요?`)) return;
      busy.value.sf2 = true;
      try {
        await apiRequest(`/api/sf2/${encodeURIComponent(cfgName)}`, { method: 'DELETE' });
        await fetchStatus();
        showToast(`설정 '${cfgName}' 삭제 완료`);
      } catch (err) {
        showToast(err.message, 'error');
      } finally {
        busy.value.sf2 = false;
      }
    };

    const uploadSF2 = async (event) => {
      const file = event.target.files?.[0];
      event.target.value = '';
      if (!file) return;
      busy.value.upload_sf2 = true;
      try {
        const form = new FormData();
        form.append('file', file);
        await apiRequest('/api/sf2/upload', { method: 'POST', body: form });
        await fetchStatus();
        if (file.name.toLowerCase().endsWith('.cfg')) {
          showToast(`설정 파일 '${file.name}' 업로드 완료 (동일 이름 SoundFont에 자동 적용)`);
        } else {
          showToast(`사운드폰트 '${file.name}' 업로드 완료`);
        }
      } catch (err) {
        showToast(err.message, 'error');
      } finally {
        busy.value.upload_sf2 = false;
      }
    };

    const selectROMSet = async (id, activate = true) => {
      if (!id) return;
      busy.value.rom = true;
      try {
        const data = await apiRequest('/api/rom/select', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ id, activate }),
        });
        applySnapshot(data);
        selectedROMSet.value = id;
        const found = romSets.value.find((r) => r.id === id);
        showToast(`MT-32 ROM '${found ? found.label : id}' 적용 완료`);
      } catch (err) {
        showToast(err.message, 'error');
      } finally {
        busy.value.rom = false;
      }
    };

    const uploadROM = async (event) => {
      const file = event.target.files?.[0];
      event.target.value = '';
      if (!file) return;
      busy.value.upload_rom = true;
      try {
        const form = new FormData();
        form.append('file', file);
        await apiRequest('/api/rom/upload', { method: 'POST', body: form });
        await fetchStatus();
        showToast(`ROM '${file.name}' 업로드 완료`);
      } catch (err) {
        showToast(err.message, 'error');
      } finally {
        busy.value.upload_rom = false;
      }
    };

    const deleteROMFile = async (name) => {
      if (!confirm(`'${name}' ROM 파일을 삭제할까요?`)) return;
      busy.value.rom = true;
      try {
        await apiRequest(`/api/rom/${encodeURIComponent(name)}`, { method: 'DELETE' });
        await fetchStatus();
        showToast(`'${name}' 삭제 완료`);
      } catch (err) {
        showToast(err.message, 'error');
      } finally {
        busy.value.rom = false;
      }
    };

    const playMidiFile = async (name) => {
      if (!name) return;
      busy.value.midi_play = true;
      try {
        const data = await apiRequest('/api/midi-files/play', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ name, port: selectedMidiPort.value }),
        });
        applySnapshot(data);
        showToast(`'${name}' 재생 시작`);
      } catch (err) {
        showToast(err.message, 'error');
      } finally {
        busy.value.midi_play = false;
      }
    };

    const stopMidiPlayback = async () => {
      busy.value.midi_play = true;
      try {
        const data = await apiRequest('/api/midi-files/stop', { method: 'POST' });
        applySnapshot(data);
        showToast('MIDI 재생 정지됨');
      } catch (err) {
        showToast(err.message, 'error');
      } finally {
        busy.value.midi_play = false;
      }
    };

    const uploadMidiFile = async (event) => {
      const file = event.target.files?.[0];
      event.target.value = '';
      if (!file) return;
      busy.value.upload_midi = true;
      try {
        const form = new FormData();
        form.append('file', file);
        await apiRequest('/api/midi-files/upload', { method: 'POST', body: form });
        await fetchStatus();
        showToast(`MIDI '${file.name}' 업로드 완료`);
      } catch (err) {
        showToast(err.message, 'error');
      } finally {
        busy.value.upload_midi = false;
      }
    };

    const deleteMidiFile = async (name) => {
      if (!confirm(`'${name}' MIDI 파일을 삭제할까요?`)) return;
      busy.value.midi_play = true;
      try {
        await apiRequest(`/api/midi-files/${encodeURIComponent(name)}`, { method: 'DELETE' });
        await fetchStatus();
        showToast(`'${name}' 삭제 완료`);
      } catch (err) {
        showToast(err.message, 'error');
      } finally {
        busy.value.midi_play = false;
      }
    };

    const fetchLicenses = async () => {
      try {
        const data = await apiRequest('/api/system/licenses');
        licenses.value = data || licenses.value;
      } catch (err) {
        console.warn('Failed to fetch licenses:', err);
      }
    };

    const stopUpdatePolling = () => {
      if (updatePollTimer) {
        clearInterval(updatePollTimer);
        updatePollTimer = null;
      }
    };

    const pollAfterRestart = () => {
      stopUpdatePolling();
      updateReconnecting.value = true;
      let attempts = 0;
      updatePollTimer = setInterval(async () => {
        attempts += 1;
        try {
          const res = await fetch('/api/status', { cache: 'no-store' });
          if (res.ok) {
            stopUpdatePolling();
            updateReconnecting.value = false;
            updateApplying.value = false;
            showToast('업데이트가 완료되어 화면을 새로고침합니다.');
            setTimeout(() => window.location.reload(), 600);
          }
        } catch (_) {
          if (attempts >= 60) {
            stopUpdatePolling();
            updateReconnecting.value = false;
            updateApplying.value = false;
            showToast('서버 재시작 응답이 지연되고 있습니다. 잠시 후 새로고침하세요.', 'error');
          }
        }
      }, 2000);
    };

    const startUpdatePolling = () => {
      stopUpdatePolling();
      updatePollTimer = setInterval(async () => {
        try {
          const res = await fetch('/api/system/update', { cache: 'no-store' });
          if (!res.ok) {
            if (updateApplying.value || updateJob.value.state === 'running') {
              pollAfterRestart();
            }
            return;
          }
          const data = await res.json();
          if (data && data.info) updateInfo.value = data.info;
          if (data && data.job) updateJob.value = data.job;
          refreshIcons();
          const st = updateJob.value.state;
          if (st === 'completed') {
            stopUpdatePolling();
            updateApplying.value = false;
            showToast(updateJob.value.message || '업데이트가 완료되었습니다.');
            setTimeout(() => window.location.reload(), 1200);
          } else if (st === 'up_to_date') {
            stopUpdatePolling();
            updateApplying.value = false;
            showToast(updateJob.value.message || '이미 최신 버전입니다.');
          } else if (st === 'failed') {
            stopUpdatePolling();
            updateApplying.value = false;
            showToast(updateJob.value.message || '업데이트에 실패했습니다.', 'error');
          }
        } catch (_) {
          if (updateApplying.value || updateJob.value.state === 'running') {
            pollAfterRestart();
          }
        }
      }, 2000);
    };

    const fetchUpdateInfo = async (refresh = false) => {
      if (!adminAuthenticated.value) return;
      updateChecking.value = true;
      try {
        const url = refresh ? '/api/system/update?refresh=1' : '/api/system/update';
        const data = await apiRequest(url);
        if (data && data.info) updateInfo.value = data.info;
        if (data && data.job) updateJob.value = data.job;
        if (updateJob.value.state === 'running') {
          startUpdatePolling();
        }
        refreshIcons();
      } catch (err) {
        showToast(err.message || '업데이트 확인에 실패했습니다.', 'error');
      } finally {
        updateChecking.value = false;
      }
    };

    const applySystemUpdate = async () => {
      const target = updateInfo.value.latest_version || '';
      if (!confirm(`v${target} 버전으로 업데이트를 진행할까요?\n설치 후 활성 서비스와 대시보드가 자동으로 재시작됩니다.`)) {
        return;
      }
      updateApplying.value = true;
      try {
        const job = await apiRequest('/api/system/update/apply', { method: 'POST' });
        if (job) updateJob.value = job;
        refreshIcons();
        if (job && job.state === 'completed') {
          updateApplying.value = false;
          showToast(job.message || '업데이트가 완료되었습니다.');
          return;
        }
        showToast('백그라운드 업데이트를 시작했습니다.');
        startUpdatePolling();
      } catch (err) {
        updateApplying.value = false;
        showToast(err.message || '업데이트 시작에 실패했습니다.', 'error');
      }
    };

    const openPowerMenu = () => {
      if (!adminAuthenticated.value) {
        pendingAdminAction.value = { type: 'power' };
        openAdminLoginModal();
        return;
      }
      showPowerModal.value = true;
      refreshIcons();
    };

    const triggerSystemAction = async (action) => {
      const label = action === 'reboot' ? '재부팅' : '종료';
      if (!confirm(`정말 시스템을 ${label}하시겠습니까?`)) return;
      powerLoading.value = true;
      try {
        const data = await apiRequest(`/api/system/${action}`, { method: 'POST' });
        showPowerModal.value = false;
        showToast((data && data.message) || `시스템 ${label} 요청 완료`);
      } catch (err) {
        showToast(err.message, 'error');
      } finally {
        powerLoading.value = false;
      }
    };

    const submitPortChange = async () => {
      const nextPort = Number(portInput.value);
      if (!Number.isInteger(nextPort) || nextPort < 1024 || nextPort > 65535) {
        showToast('포트 번호는 1024~65535 사이여야 합니다.', 'error');
        return;
      }
      if (nextPort === Number(appPort.value)) {
        return;
      }
      if (!confirm(`웹 대시보드 포트를 ${appPort.value} → ${nextPort}(으)로 변경할까요?\n변경 시 서비스가 재시작됩니다.`)) {
        return;
      }
      portLoading.value = true;
      try {
        const data = await apiRequest('/api/system/port', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ port: nextPort }),
        });
        if (data && data.restarting) {
          if (window.location.port) {
            showToast(`포트가 ${nextPort}번으로 변경됩니다. 잠시 후 새 주소로 이동합니다...`);
            setTimeout(() => {
              window.location.href = `${window.location.protocol}//${window.location.hostname}:${nextPort}${window.location.pathname}`;
            }, 2200);
          } else {
            showToast(`포트가 ${nextPort}번으로 변경되었습니다. Nginx 사용 시 setup-nginx.sh를 다시 실행하세요.`);
          }
        } else {
          appPort.value = nextPort;
          showToast(`포트 설정이 ${nextPort}번으로 업데이트되었습니다.`);
        }
      } catch (err) {
        showToast(err.message, 'error');
      } finally {
        portLoading.value = false;
      }
    };

    const formatBytes = (bytes) => {
      const n = Number(bytes || 0);
      if (n < 1024) return `${n} B`;
      if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
      return `${(n / (1024 * 1024)).toFixed(1)} MB`;
    };

    onMounted(() => {
      applyTheme(themeMode.value);
      if (window.matchMedia) {
        const mq = window.matchMedia('(prefers-color-scheme: light)');
        if (mq && typeof mq.addEventListener === 'function') {
          mq.addEventListener('change', () => {
            if (themeMode.value === 'system') applyTheme('system');
          });
        }
      }
      refreshIcons();
      fetchStatus();
      fetchLicenses();
      fetchAuthStatus();

      setInterval(() => {
        if (document.visibilityState === 'visible') {
          fetchStatus();
      fetchLicenses();
      fetchAuthStatus();
        }
      }, 3000);

      document.addEventListener('visibilitychange', () => {
        if (document.visibilityState === 'visible') {
          fetchStatus();
      fetchLicenses();
      fetchAuthStatus();
        }
      });
    });

    return {
      activeTab,
      tabs,
      engineOptions,
      engineLabel,
      themeIcon,
      themeTitle,
      cycleTheme,
      status,
      sinks,
      sf2Files,
      romFiles,
      romSets,
      midiFiles,
      playback,
      midiPorts,
      hatConfig,
      appVersion,
      appPort,
      portInput,
      portLoading,
      hostname,
      mockMode,
      selectedSF2,
      selectedROMSet,
      selectedMidiPort,
      midiPlayPorts,
      showPowerModal,
      powerLoading,
      licenseTab,
      licenses,
      updateInfo,
      updateJob,
      updateChecking,
      updateApplying,
      updateReconnecting,
      fetchUpdateInfo,
      applySystemUpdate,
      musicDashboard,
      musicDashboardUrl,
      adminAuthenticated,
      adminDefaultPassword,
      showAdminLoginModal,
      adminLoginPassword,
      adminLoginError,
      adminLoginLoading,
      adminCurPassInput,
      adminNewPassInput,
      adminConfirmPassInput,
      adminPassChangeLoading,
      adminPassChangeError,
      adminPassChangeSuccess,
      busy,
      toast,
      selectTab,
      fetchStatus,
      openAdminLoginModal,
      closeAdminLoginModal,
      submitAdminLogin,
      logoutAdmin,
      submitAdminPasswordChange,
      openPowerMenu,
      triggerSystemAction,
      submitPortChange,
      setEngine,
      toggleService,
      onVolumeInput,
      applyVolume,
      setPresetVolume,
      toggleMute,
      setDefaultSink,
      selectSF2File,
      deleteSF2File,
      deleteSF2Cfg,
      uploadSF2,
      selectROMSet,
      uploadROM,
      deleteROMFile,
      playMidiFile,
      stopMidiPlayback,
      uploadMidiFile,
      deleteMidiFile,
      formatBytes,
    };
  },
}).mount('#app');
