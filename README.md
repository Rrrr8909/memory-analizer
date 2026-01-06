# Memory Analyzer

## 📋 Описание проекта

CLI-утилита на Go, которая показывает сводку по системной памяти и топ процессов по потреблению RAM для Linux и macOS.

## 🛠 Основные функции

- Мониторинг общей, использованной и доступной памяти, а также swap
- Список процессов, отсортированных по потреблению памяти, с укороченными именами
- Периодическое обновление дашборда в консоли
- Поддержка Linux (`/proc`) и macOS (`sysctl`, `vm_stat`)

## 🚀 Установка и запуск

### Требования

- Go 1.25 или выше

### Установка

1. Клонируйте репозиторий
   ```bash
   git clone https://github.com/Rrrr8909/memory-analizer.git
   ```
2. Перейдите в директорию проекта
   ```bash
   cd memory-analizer
   ```
3. Запустите программу
   ```bash
   go run main.go
   ```

## 🎮 Примеры использования

### Пример запуска
```bash
=== Memory Analyzer ===

System Memory:
Total:     15.35 GB
Used:       7.57 GB (49.3%)
Available:  7.78 GB
Swap Used:      0 B (0.0%)

Top Memory Processes:
PID     NAME               MEMORY
--------------------------------
4474    goland            2.43 GB
3642    jetbrains-toolb 493.44 MB
25024   firefox         478.54 MB
7922    full-line-infer 370.76 MB
4925    yandex_browser  366.71 MB
4087    yandex_browser  354.82 MB
2630    gnome-shell     328.07 MB
2854    gnome-software  323.93 MB
8036    update-manager  278.80 MB

Updated: 2026-01-06 22:47:28
Press Ctrl+C to exit

Received signal: interrupt
Shutting down...
```
