package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/joho/godotenv"
	_ "github.com/lib/pq"
	"github.com/qqlll4/task-bot/internal/models"
)

var botToken string

func sendMessage(chatID int, message string, replyMarkup interface{}) {
	url := fmt.Sprintf("https://api.telegram.org/bot%s/sendMessage", botToken)

	answerData := map[string]interface{}{
		"chat_id": chatID,
		"text":    message,
	}

	if replyMarkup != nil {
		answerData["reply_markup"] = replyMarkup
	}

	jsonData, err := json.Marshal(answerData)
	if err != nil {
		log.Printf("Ошибка маршалинга JSON: %v", err)
		return
	}
	_, err = http.Post(url, "application/json", bytes.NewBuffer(jsonData))
	if err != nil {
		log.Printf("Reply sending error: %v", err)
		return
	}
}

func showTasks(db *sql.DB, chatID int) {
	rows, err := db.Query("SELECT id, title FROM tasks WHERE user_id = $1 ORDER BY id", chatID)
	if err != nil {
		log.Printf("Ошибка получения данных пользователя из БД: %v", err)
		return
	}
	defer rows.Close()

	replyText := "Вот твой список задач:\n\n"
	hasTasks := false
	cnt := 1

	for rows.Next() {
		hasTasks = true
		var id int
		var title string

		err := rows.Scan(&id, &title)
		if err != nil {
			log.Printf("Ошибка сканирования строки: %v", err)
			continue
		}

		replyText += fmt.Sprintf("%d. %s\n\n", cnt, title)
		cnt++
	}

	if !hasTasks {
		replyText = "У тебя пока нет задач"
	}

	sendMessage(chatID, replyText, nil)
}

func main() {
	err := godotenv.Load()
	if err != nil {
		log.Fatalf("Ошибка загрузки файла .env: %v", err)
	}

	botToken = os.Getenv("BOT_TOKEN")
	connStr := os.Getenv("DATABASE_URL")

	db, err := sql.Open("postgres", connStr)
	if err != nil {
		log.Fatalf("Ошибка открытия базы данных: %v", err)
	}
	defer db.Close()

	err = db.Ping()
	if err != nil {
		log.Fatalf("База данных недоступна: %v", err)
	}
	log.Println("Успешное подключение к сети!")

	http.HandleFunc("/webhook", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			w.Write([]byte("method not allowed"))
			return
		}

		body, err := io.ReadAll(r.Body)
		if err != nil {
			log.Printf("Ошибка чтения тела: %v", err)
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		defer r.Body.Close()

		var update models.Update
		err = json.Unmarshal(body, &update)
		if err != nil {
			log.Printf("Ошибка парсинга JSON: %v", err)
			w.WriteHeader(http.StatusOK)
			return
		}

		if update.Message != nil {
			log.Printf("ChatID: %d, Text: %s", update.Message.Chat.ID, update.Message.Text)

			botTag := "@Tasksjsonbot "
			if strings.HasPrefix(strings.ToLower(update.Message.Text), strings.ToLower(botTag)) {
				update.Message.Text = update.Message.Text[len(botTag):]
			}

			if update.Message.Text == "/start" {
				replyText := "Привет! Я таск-бот. Чем могу помочь?"
				sendMessage(update.Message.Chat.ID, replyText, nil)

			} else if update.Message.Text == "/help" {
				replyText := "Доступны следующие команды:\n\nℹ️  /help - Справка по работе с ботом.\n\n" +
					"➕  /add <текст задачи> - Создать новую задачу.\n\n" +
					"✅  /done <номер> - Отметить задачу как выполненную.\n\n" +
					"📋  /tasks - Показать список всех текущих задач.\n\n" +
					"Используй кнопки ниже, чтобы быстро заполнить шаблон команды"

				keyboard := map[string]interface{}{
					"inline_keyboard": [][]map[string]interface{}{
						{
							{
								"text":                             "Создать задачу",
								"switch_inline_query_current_chat": "/add ",
							},
							{
								"text":                             "Выполнить задачу",
								"switch_inline_query_current_chat": "/done ",
							},
						},
					},
				}

				sendMessage(update.Message.Chat.ID, replyText, keyboard)

			} else if strings.HasPrefix(update.Message.Text, "/add") {
				replyText := strings.TrimPrefix(update.Message.Text, "/add")
				replyText = strings.TrimSpace(replyText)

				if len(replyText) == 0 {
					sendMessage(update.Message.Chat.ID, "Введите задачу после команды /add", nil)
				} else {
					query := "INSERT INTO tasks (user_id, title) VALUES ($1, $2)"
					_, err := db.Exec(query, update.Message.Chat.ID, replyText)
					if err != nil {
						log.Printf("Ошибка вставки значений в БД: %v", err)
						sendMessage(update.Message.Chat.ID, "Временные неполадки. Возникла ошибка работы с базой данных. В скором времени все будет устранено!", nil)
					} else {
						sendMessage(update.Message.Chat.ID, "Задача добавлена", nil)
						showTasks(db, update.Message.Chat.ID)
					}
				}

			} else if update.Message.Text == "/tasks" {
				showTasks(db, update.Message.Chat.ID)

			} else if strings.HasPrefix(update.Message.Text, "/done") {
				idStr := strings.TrimPrefix(update.Message.Text, "/done")
				idStr = strings.TrimSpace(idStr)

				if len(idStr) == 0 {
					sendMessage(update.Message.Chat.ID, "Вы ввели пустой номер задачи для команды /done.", nil)
				} else {
					idNum, err := strconv.Atoi(idStr)
					if err != nil {
						log.Printf("Ошибка чтения значение /done: %v", err)
						sendMessage(update.Message.Chat.ID, "Пожалуйста, укажи корректный номер задачи. Пример: /done 5", nil)
					} else {
						query := `
							DELETE FROM tasks 
							WHERE id = (
								SELECT id FROM tasks 
								WHERE user_id = $1 
								ORDER BY id 
								LIMIT 1 OFFSET $2
							)`
						res, err := db.Exec(query, update.Message.Chat.ID, idNum-1)
						if err != nil {
							log.Printf("Ошибка удаления из БД: %v", err)
							sendMessage(update.Message.Chat.ID, "Не удалось удалить задачу. Попробуй позже.", nil)
						} else {
							rowsAffected, _ := res.RowsAffected()
							if rowsAffected == 0 {
								sendMessage(update.Message.Chat.ID, "Задача с таким номером не найдена", nil)
							} else {
								sendMessage(update.Message.Chat.ID, "Задача успешно удалена", nil)
								showTasks(db, update.Message.Chat.ID)
							}
						}
					}
				}

			} else {
				replyText := "Неизвестная команда. Используйте команду /help"
				sendMessage(update.Message.Chat.ID, replyText, nil)
			}
		}

		w.WriteHeader(http.StatusOK)
		w.Write([]byte("ok"))
	})

	srv := &http.Server{
		Addr: ":8080",
	}

	go func() {
		err := srv.ListenAndServe()
		if err != nil && err != http.ErrServerClosed {
			log.Fatalf("Server failed: %v", err)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, os.Interrupt, syscall.SIGTERM)

	<-quit

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	err = srv.Shutdown(ctx)
	if err != nil {
		log.Printf("Сервер остановлен неправильно: %v", err)
	}
	log.Println("Сервер успешно остановлен!")
}
