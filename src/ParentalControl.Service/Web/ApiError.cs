using Microsoft.AspNetCore.Http;

namespace ParentalControl.Service.Web;

/// <summary>An error the web can translate: code is one of ErrorCodes, args fill its text.</summary>
public static class ApiError
{
    public static IResult Result(string code, string message, int status = 400, object? args = null) =>
        Results.Json(new { error = message, code, args }, statusCode: status);
}
