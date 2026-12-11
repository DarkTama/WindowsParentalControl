using System.Collections.ObjectModel;
using CommunityToolkit.Mvvm.ComponentModel;
using CommunityToolkit.Mvvm.Input;
using ParentalControl.Admin.Services;
using ParentalControl.Core;
using ParentalControl.Core.Data;
using ParentalControl.Core.Setup;
using ParentalControl.Shared;

namespace ParentalControl.Admin.ViewModels;

/// <summary>
/// First-run setup: children, base schedule, Telegram and sign-in code, done. Limits are written once,
/// when the schedule step is left, so closing the app before that changes nothing.
/// </summary>
public partial class WizardViewModel : ObservableObject
{
    private const int Children = 0, Schedule = 1, Connect = 2, Done = 3;

    private readonly Action _finished;
    private readonly Func<IEnumerable<WindowsAccount>> _accounts;
    private readonly Action<string?> _loadError;
    private readonly Func<string, string, bool> _confirm;
    private readonly Dictionary<int, ChildSchedule> _drafts = [];
    private List<ChildSchedule> _pages = [];

    [ObservableProperty]
    [NotifyPropertyChangedFor(nameof(IsChildrenStep), nameof(IsScheduleStep), nameof(IsConnectStep), nameof(IsDoneStep),
        nameof(CanGoBack), nameof(Progress))]
    [NotifyCanExecuteChangedFor(nameof(NextCommand))]
    private int _stepIndex;

    /// <summary>Which child's page the schedule step shows.</summary>
    [ObservableProperty]
    [NotifyPropertyChangedFor(nameof(Child), nameof(ScheduleTitle))]
    private int _childIndex;

    [ObservableProperty]
    private string _error = "";

    /// <param name="accounts">The Windows accounts; replaced by UiSmoke.</param>
    /// <param name="loadError">Shows or clears the shell's account error banner.</param>
    /// <param name="confirm">The yes/no box (title, text), replaceable so a check can answer it.</param>
    public WizardViewModel(Action finished, Func<IEnumerable<WindowsAccount>>? accounts = null,
        Func<IEnumerable<NetworkCandidate>>? network = null, Action<string?>? loadError = null, Func<string, string, bool>? confirm = null)
    {
        _confirm = confirm ?? Desktop.Confirm;
        _finished = finished;
        _accounts = accounts ?? UserDiscovery.GetAccounts;
        _loadError = loadError ?? (_ => { });
        Web = new WebAccessViewModel(network);
        ShowLanguage = string.IsNullOrWhiteSpace(SettingsRepository.Get(SettingsRepository.KeyLanguagePreset));
        Totp.PropertyChanged += (_, e) =>
        {
            if (e.PropertyName == nameof(TotpViewModel.IsEnabled)) NextCommand.NotifyCanExecuteChanged();
        };
        LoadAccounts();
    }

    public TotpViewModel Totp { get; } = new();
    public TelegramViewModel Telegram { get; } = new();
    public WebAccessViewModel Web { get; }

    public ObservableCollection<AccountRow> Accounts { get; } = [];
    public ObservableCollection<string> Administrators { get; } = [];
    public bool HasNoAccounts => Accounts.Count == 0;
    public bool HasAdministrators => Administrators.Count > 0;
    public bool NeedsChild => Accounts.Count > 0 && !Accounts.Any(a => a.IsChild);

    /// <summary>Offered on a first run only: later the language is changed on the web.</summary>
    public bool ShowLanguage { get; }

    private string _language = "id";
    public bool IsLanguageId { get => _language == "id"; set { if (value) ChooseLanguage("id"); } }
    public bool IsLanguageEn { get => _language == "en"; set { if (value) ChooseLanguage("en"); } }

    public bool IsChildrenStep => StepIndex == Children;
    public bool IsScheduleStep => StepIndex == Schedule;
    public bool IsConnectStep => StepIndex == Connect;
    public bool IsDoneStep => StepIndex == Done;
    public bool CanGoBack => StepIndex > Children;
    public string Progress => L.T("admin.step.progress", StepIndex + 1, Done + 1);

    public ChildSchedule? Child => ChildIndex >= 0 && ChildIndex < _pages.Count ? _pages[ChildIndex] : null;
    public string ScheduleTitle => L.T("admin.schedule.title", Child?.Username ?? "");

    private void ChooseLanguage(string language)
    {
        _language = language;
        try
        {
            SettingsRepository.ApplyLanguagePreset(language);
        }
        catch (Exception ex)
        {
            Error = L.T("admin.error", ex.Message);
            return;
        }
        if (System.Windows.Application.Current is { } app) L.Load(app, language);

        // Text set from code does not follow the dictionary swap by itself
        OnPropertyChanged(nameof(Progress));
        OnPropertyChanged(nameof(ScheduleTitle));
    }

    /// <summary>Reads Windows again. Ticks made on screen survive; a new row is ticked if already limited.</summary>
    private void LoadAccounts()
    {
        var ticks = Accounts.ToDictionary(a => a.UserId, a => a.IsChild);
        List<WindowsAccount>? windows = null;
        try
        {
            windows = _accounts().ToList();
            UserSync.Apply(windows);
            _loadError(null);
        }
        catch (Exception ex)
        {
            _loadError(L.T("admin.children.load_failed", ex.Message));
        }

        Accounts.Clear();
        Administrators.Clear();
        try
        {
            var standard = windows?.Where(a => !a.IsAdmin).Select(a => a.Sid).ToHashSet();
            // A limited account Windows no longer lists (disabled, deleted) stays, so it can be unmarked
            foreach (var user in UserRepository.GetAll().Where(u => u.IsRestricted || standard?.Contains(u.Sid) != false))
            {
                var row = new AccountRow(user.Id, user.Username, ticks.GetValueOrDefault(user.Id, user.IsRestricted));
                row.PropertyChanged += (_, _) => ChildrenChanged();
                Accounts.Add(row);
            }
        }
        catch (Exception ex)
        {
            _loadError(L.T("admin.children.load_failed", ex.Message));
        }
        foreach (var admin in windows?.Where(a => a.IsAdmin) ?? []) Administrators.Add(admin.Username);

        OnPropertyChanged(nameof(HasNoAccounts));
        OnPropertyChanged(nameof(HasAdministrators));
        ChildrenChanged();
    }

    private void ChildrenChanged()
    {
        OnPropertyChanged(nameof(NeedsChild));
        NextCommand.NotifyCanExecuteChanged();
    }

    partial void OnStepIndexChanged(int value)
    {
        Error = "";
        if (value == Schedule) BuildPages();
    }

    /// <summary>One page per ticked child. A page already filled in keeps what was typed.</summary>
    private void BuildPages()
    {
        _pages = Accounts.Where(a => a.IsChild).Select(a =>
        {
            if (!_drafts.TryGetValue(a.UserId, out var draft))
                _drafts[a.UserId] = draft = new ChildSchedule(a.UserId, a.Username, LimitRepository.GetByUserId(a.UserId));
            return draft;
        }).ToList();
        ChildIndex = Math.Clamp(ChildIndex, 0, Math.Max(0, _pages.Count - 1));
        OnPropertyChanged(nameof(Child));
        OnPropertyChanged(nameof(ScheduleTitle));
    }

    private bool CanGoNext() => StepIndex switch
    {
        Children => Accounts.Any(a => a.IsChild),
        Connect => Totp.IsEnabled,
        _ => true
    };

    [RelayCommand(CanExecute = nameof(CanGoNext))]
    private void Next()
    {
        Error = "";
        try
        {
            switch (StepIndex)
            {
                case Children:
                    if (ShowLanguage && string.IsNullOrWhiteSpace(SettingsRepository.Get(SettingsRepository.KeyLanguagePreset)))
                        ChooseLanguage(_language);
                    ChildIndex = 0;
                    StepIndex = Schedule;
                    break;
                case Schedule:
                    if (Child is { } child && !child.Validate()) return;
                    if (ChildIndex < _pages.Count - 1) ChildIndex++;
                    else Commit();
                    break;
                case Connect:
                    if (!string.IsNullOrWhiteSpace(Telegram.Token) && !string.IsNullOrWhiteSpace(Telegram.ChatId))
                        Telegram.Save();
                    StepIndex = Done;
                    break;
                default:
                    _finished();
                    break;
            }
        }
        catch (Exception ex)
        {
            Error = L.T("admin.error", ex.Message);
        }
    }

    /// <summary>Asks about every child being unmarked first, so a "No" leaves everything as it was.</summary>
    private void Commit()
    {
        var ticked = _pages.Select(p => p.UserId).ToHashSet();
        var unmarked = UserRepository.GetAll().Where(u => u.IsRestricted && !ticked.Contains(u.Id)).ToList();
        foreach (var user in unmarked)
        {
            if (_confirm(L.T("admin.children.unmark_title"), L.T("admin.children.unmark_body", user.Username))) continue;
            StepIndex = Children;
            return;
        }

        foreach (var user in unmarked) ChildSetup.Remove(user.Id);
        foreach (var page in _pages) ChildSetup.Add(page.UserId, page.ToSchedule());

        // What is saved now is "the current schedule" if the parent comes back to this step
        _drafts.Clear();
        StepIndex = Connect;
    }

    [RelayCommand]
    private void Back()
    {
        if (StepIndex == Schedule && ChildIndex > 0)
        {
            ChildIndex--;
            return;
        }
        if (StepIndex == Connect)
        {
            // Back lands on the last child, the page Next left from
            ChildIndex = int.MaxValue;
        }
        if (StepIndex > Children) StepIndex--;
    }

    [RelayCommand]
    private void Reload()
    {
        Error = "";
        LoadAccounts();
    }

    [RelayCommand]
    private void OpenWeb() => MainViewModel.OpenWeb();
}

public partial class AccountRow : ObservableObject
{
    [ObservableProperty]
    private bool _isChild;

    public AccountRow(int userId, string username, bool isChild)
    {
        UserId = userId;
        Username = username;
        _isChild = isChild;
    }

    public int UserId { get; }
    public string Username { get; }
}

/// <summary>What the schedule step holds for one child until it is written.</summary>
public partial class ChildSchedule : ObservableObject
{
    private bool _longWeekend;

    [ObservableProperty]
    [NotifyPropertyChangedFor(nameof(IsEditable))]
    private bool _keep;

    [ObservableProperty]
    private string _minutes = "";

    [ObservableProperty]
    private string _start = "";

    [ObservableProperty]
    private string _end = "";

    [ObservableProperty]
    private string _error = "";

    public ChildSchedule(int userId, string username, Core.Models.LimitConfig? limit)
    {
        UserId = userId;
        Username = username;
        HasLimit = limit != null;
        _keep = HasLimit;
        Fill(limit == null ? SetupSchedule.Default : new(limit.DailyMinutes, limit.ScheduleStart, limit.ScheduleEnd));
    }

    public int UserId { get; }
    public string Username { get; }
    public bool HasLimit { get; }
    public bool IsEditable => !Keep;

    // A chip stays selected only while the fields still hold its numbers
    public bool IsSchool { get => !_longWeekend && Matches("school"); set { if (value) Apply("school"); } }
    public bool IsWeekend { get => _longWeekend; set { if (value) Apply("weekend"); } }
    public bool IsHoliday { get => !_longWeekend && Matches("holiday"); set { if (value) Apply("holiday"); } }

    private void Apply(string preset) => Fill(SetupSchedule.Preset(preset));

    private void Fill(SetupSchedule schedule)
    {
        _longWeekend = schedule.LongWeekend;
        Minutes = schedule.DailyMinutes.ToString();
        Start = schedule.Start.ToString("HH:mm");
        End = schedule.End.ToString("HH:mm");
        PresetChanged();
    }

    private bool Matches(string preset) =>
        SetupSchedule.TryParse(Minutes, Start, End, false, out var typed) == ScheduleError.None
        && typed == SetupSchedule.Preset(preset);

    private void PresetChanged()
    {
        OnPropertyChanged(nameof(IsSchool));
        OnPropertyChanged(nameof(IsWeekend));
        OnPropertyChanged(nameof(IsHoliday));
    }

    partial void OnMinutesChanged(string value) => Edited();
    partial void OnStartChanged(string value) => Edited();
    partial void OnEndChanged(string value) => Edited();
    partial void OnKeepChanged(bool value) => Error = "";

    private void Edited()
    {
        Error = "";
        PresetChanged();
    }

    public bool Validate()
    {
        Error = Keep ? "" : SetupSchedule.TryParse(Minutes, Start, End, _longWeekend, out _) switch
        {
            ScheduleError.Minutes => L.T("admin.schedule.invalid_minutes"),
            ScheduleError.Time => L.T("admin.schedule.invalid_time"),
            ScheduleError.Window => L.T("admin.schedule.invalid_window"),
            _ => ""
        };
        return Error.Length == 0;
    }

    /// <returns>Null when the current schedule is kept.</returns>
    public SetupSchedule? ToSchedule()
    {
        if (Keep) return null;
        if (SetupSchedule.TryParse(Minutes, Start, End, _longWeekend, out var schedule) != ScheduleError.None)
            throw new InvalidOperationException(L.T("admin.schedule.invalid_time"));
        return schedule;
    }
}
