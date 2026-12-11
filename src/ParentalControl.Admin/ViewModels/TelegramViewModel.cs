using System.Net.Http;
using System.Net.Http.Json;
using System.Text.Json.Nodes;
using CommunityToolkit.Mvvm.ComponentModel;
using CommunityToolkit.Mvvm.Input;
using ParentalControl.Core.Data;
using ParentalControl.Core.Setup;
using ParentalControl.Shared;

namespace ParentalControl.Admin.ViewModels;

public partial class TelegramViewModel : ObservableObject
{
    [ObservableProperty]
    private string _token = SettingsRepository.Get(SettingsRepository.KeyTelegramBotToken);

    [ObservableProperty]
    private string _chatId = SettingsRepository.Get(SettingsRepository.KeyTelegramChatId);

    [ObservableProperty]
    private string _status = "";

    [ObservableProperty]
    [NotifyCanExecuteChangedFor(nameof(DetectCommand), nameof(TestCommand), nameof(SaveCommand))]
    private bool _isBusy;

    private bool NotBusy => !IsBusy;

    [RelayCommand(CanExecute = nameof(NotBusy))]
    public void Save()
    {
        try
        {
            TelegramSetup.Save(Token, ChatId);
            Status = L.T("admin.telegram.saved");
        }
        catch (Exception ex)
        {
            Status = L.T("admin.error", ex.Message);
        }
    }

    [RelayCommand(CanExecute = nameof(NotBusy))]
    private async Task Detect()
    {
        var token = Token.Trim();
        if (token.Length == 0)
        {
            Status = L.T("admin.telegram.need_token");
            return;
        }

        await Run(token, async client =>
        {
            var reply = await client.GetStringAsync($"https://api.telegram.org/bot{token}/getUpdates");
            if (!TelegramSetup.TryParseChat(reply, out var id, out var name)) return L.T("admin.telegram.none");

            ChatId = id;
            return L.T("admin.telegram.found", id, name);
        });
    }

    [RelayCommand(CanExecute = nameof(NotBusy))]
    private async Task Test()
    {
        if (TelegramSetup.TestInputError(Token, ChatId) is { } problem)
        {
            Status = L.T(problem);
            return;
        }

        var token = Token.Trim();
        var chat = ChatId.Trim();
        await Run(token, async client =>
        {
            using var response = await client.PostAsJsonAsync($"https://api.telegram.org/bot{token}/sendMessage",
                new { chat_id = chat, text = L.T("admin.telegram.test_message", Environment.MachineName) });
            if (response.IsSuccessStatusCode) return L.T("admin.telegram.sent");

            string? description = null;
            try
            {
                description = JsonNode.Parse(await response.Content.ReadAsStringAsync())?["description"]?.ToString();
            }
            catch (System.Text.Json.JsonException)
            {
            }
            return L.T("admin.telegram.failed", description ?? response.StatusCode.ToString());
        });
    }

    private async Task Run(string token, Func<HttpClient, Task<string>> call)
    {
        IsBusy = true;
        Status = L.T("admin.telegram.checking");
        try
        {
            using var client = new HttpClient { Timeout = TimeSpan.FromSeconds(10) };
            Status = await call(client);
        }
        catch (Exception ex)
        {
            // The token is part of the URL, so keep it out of anything shown on screen
            Status = L.T("admin.telegram.failed", ex.Message.Replace(token, "***"));
        }
        finally
        {
            IsBusy = false;
        }
    }
}
