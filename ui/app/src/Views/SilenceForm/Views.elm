-- Modified by Alertmanager NG for the silence editor and matching alerts.


module Views.SilenceForm.Views exposing (view)

import Data.GettableAlert exposing (GettableAlert)
import Html exposing (Html, button, div, h2, h3, i, input, label, p, section, small, strong, text)
import Html.Attributes exposing (attribute, class, placeholder, style, value)
import Html.Events exposing (on, onClick, onInput)
import Json.Decode as Decode
import Utils.DateTimePicker.Views exposing (viewDateTimePicker)
import Utils.Filter exposing (SilenceFormGetParams)
import Utils.FormValidation exposing (ValidatedField, ValidationState(..))
import Utils.Keyboard exposing (keys, onKeyDown)
import Utils.Types exposing (ApiData)
import Utils.Views exposing (loading, validatedField, validatedTextareaField)
import Views.FilterBar.Types as FilterBar
import Views.FilterBar.Views as FilterBar
import Views.Shared.SilencePreview
import Views.SilenceForm.Types exposing (Model, SilenceForm, SilenceFormFieldMsg(..), SilenceFormMsg(..), hasAnnotationKey, parseAnnotation)


view : Maybe String -> SilenceFormGetParams -> String -> Model -> Html SilenceFormMsg
view maybeId silenceFormGetParams defaultCreator { form, filterBar, filterBarValid, annotationsValid, silenceId, alerts, activeAlertId } =
    let
        resetClick =
            case maybeId of
                Just silenceId_ ->
                    FetchSilence silenceId_

                Nothing ->
                    NewSilenceFromMatchersAndComment defaultCreator silenceFormGetParams
    in
    div [ class "silence-split" ]
        [ div [ class "silence-panel silence-editor" ]
            [ matchersInput filterBarValid filterBar
            , timeInput form.startsAt form.endsAt form.duration
            , validatedField input
                "Created by (optional)"
                ""
                (UpdateCreatedBy >> UpdateField)
                (Noop |> UpdateField)
                form.createdBy
            , validatedTextareaField
                "Comment (optional)"
                ""
                (UpdateComment >> UpdateField)
                (Noop |> UpdateField)
                form.comment
            , annotationsInput annotationsValid form
            , case silenceId of
                Utils.Types.Failure error ->
                    Utils.Views.error error

                Utils.Types.Loading ->
                    loading

                _ ->
                    text ""
            , silenceActionButtons maybeId resetClick
            ]
        , section [ class "silence-panel silence-preview", attribute "aria-live" "polite" ]
            [ h2 [] [ text "Matching alerts" ]
            , informationBlock activeAlertId alerts
            ]
        , dateTimePickerDialog form
        ]


dateTimePickerDialog : SilenceForm -> Html SilenceFormMsg
dateTimePickerDialog form =
    if form.viewDateTimePicker then
        let
            close =
                UpdateField CloseDateTimePicker

            escape key =
                if key == "Escape" then
                    Decode.succeed close

                else
                    Decode.fail "Not the Escape key"
        in
        div [ class "silence-picker" ]
            [ div
                [ class "modal fade show"
                , style "display" "block"
                , attribute "role" "dialog"
                , attribute "aria-modal" "true"
                , attribute "aria-labelledby" "silence-picker-title"
                , on "keydown" (Decode.field "key" Decode.string |> Decode.andThen escape)
                ]
                [ div [ class "modal-dialog modal-dialog-centered" ]
                    [ div [ class "modal-content" ]
                        [ div [ class "modal-header" ]
                            [ h3 [ Html.Attributes.id "silence-picker-title" ] [ text "Date and time (UTC)" ]
                            , button
                                [ class "close"
                                , onClick close
                                , attribute "aria-label" "Close"
                                , Html.Attributes.id "silence-picker-close"
                                ]
                                [ text "×" ]
                            ]
                        , div [ class "modal-body" ]
                            [ viewDateTimePicker form.dateTimePicker |> Html.map UpdateDateTimePicker ]
                        , div [ class "modal-footer" ]
                            [ button [ class "btn btn-outline-info", onClick close ]
                                [ text "Cancel" ]
                            , button
                                [ class "btn btn-primary"
                                , onClick (UpdateTimesFromPicker |> UpdateField)
                                ]
                                [ text "Set date and time" ]
                            ]
                        ]
                    ]
                ]
            , div [ class "modal-backdrop fade show" ] []
            ]

    else
        text ""


timeInput : ValidatedField -> ValidatedField -> ValidatedField -> Html SilenceFormMsg
timeInput startsAt endsAt duration =
    let
        shortcut value_ =
            button
                [ class "btn btn-outline-info"
                , onClick (UpdateField (UpdateDuration value_))
                ]
                [ text value_ ]
    in
    div [ class "silence-time" ]
        [ div [ class "silence-dates" ]
            [ validatedField input
                "Starts"
                ""
                (UpdateStartsAt >> UpdateField)
                (ValidateTime |> UpdateField)
                startsAt
            , validatedField input
                "Ends"
                ""
                (UpdateEndsAt >> UpdateField)
                (ValidateTime |> UpdateField)
                endsAt
            ]
        , div [ class "silence-row" ]
            [ small [] [ text "Use ISO 8601 dates. The calendar uses UTC." ]
            , button
                [ class "btn btn-outline-info"
                , Html.Attributes.id "silence-calendar"
                , onClick (OpenDateTimePicker |> UpdateField)
                ]
                [ i [ class "fa fa-calendar", attribute "aria-hidden" "true" ] []
                , text " Calendar"
                ]
            ]
        , div [ class "silence-duration" ]
            [ validatedField input
                "Duration"
                ""
                (UpdateDuration >> UpdateField)
                (ValidateTime |> UpdateField)
                duration
            , div [ class "silence-actions" ] (List.map shortcut [ "30m", "1h", "2h", "6h", "1d" ])
            ]
        , small [] [ text "Combine weeks, days, hours, minutes or seconds, for example 1h 30m." ]
        ]


matchersInput : Utils.FormValidation.ValidationState -> FilterBar.Model -> Html SilenceFormMsg
matchersInput filterBarValid filterBar =
    let
        errorClass =
            case filterBarValid of
                Invalid _ ->
                    " has-danger"

                _ ->
                    ""
    in
    div [ class ("silence-matchers" ++ errorClass) ]
        [ label [ Html.Attributes.for "filter-bar-matcher" ]
            [ strong [] [ text "Matchers" ]
            ]
        , FilterBar.view { showSilenceButton = False } filterBar |> Html.map MsgForFilterBar
        , case filterBarValid of
            Invalid error ->
                div [ class "form-control-feedback" ] [ text error ]

            _ ->
                text ""
        ]


annotationsInput : Utils.FormValidation.ValidationState -> SilenceForm -> Html SilenceFormMsg
annotationsInput annotationsValid form =
    let
        errorClass =
            case annotationsValid of
                Invalid _ ->
                    " has-danger"

                _ ->
                    ""

        isValid =
            if form.annotationText == "" then
                True

            else
                case parseAnnotation form.annotationText of
                    Just ( key, _ ) ->
                        not (hasAnnotationKey key form.annotations)

                    Nothing ->
                        False

        addButtonEnabled =
            form.annotationText /= "" && isValid

        keyDown key =
            if key == keys.enter then
                -- Enter key
                if addButtonEnabled then
                    AddAnnotation |> UpdateField

                else
                    UpdateField Noop

            else
                UpdateField Noop
    in
    div [ class ("silence-annotations" ++ errorClass) ]
        [ label [ Html.Attributes.for "silence-annotation" ]
            [ strong [] [ text "Annotations (optional) " ]
            , small [ class "text-muted" ] [ text "key=value pairs" ]
            ]
        , div [ class "row no-gutters align-items-start" ]
            (List.map viewAnnotation form.annotations
                ++ [ div [ class "col" ]
                        [ div [ class "input-group" ]
                            [ input
                                [ class "form-control"
                                , Html.Attributes.id "silence-annotation"
                                , placeholder "key=value"
                                , value form.annotationText
                                , onInput (UpdateAnnotationText >> UpdateField)
                                , onKeyDown keyDown
                                ]
                                []
                            , div [ class "input-group-append" ]
                                [ button
                                    [ class "btn btn-primary"
                                    , attribute "aria-label" "Add annotation"
                                    , onClick (AddAnnotation |> UpdateField)
                                    , Html.Attributes.disabled (not addButtonEnabled)
                                    ]
                                    [ text "+" ]
                                ]
                            ]
                        ]
                   ]
            )
        , case annotationsValid of
            Invalid error ->
                div [ class "form-control-feedback" ] [ text error ]

            _ ->
                text ""
        ]


viewAnnotation : ( String, String ) -> Html SilenceFormMsg
viewAnnotation annotation =
    div [ class "col col-auto" ]
        [ div [ class "btn-group mr-2 mb-2" ]
            [ button
                [ class "btn btn-outline-info"
                , onClick (DeleteAnnotation True annotation |> UpdateField)
                ]
                [ text (Tuple.first annotation ++ "=" ++ Tuple.second annotation) ]
            , button
                [ class "btn btn-outline-danger"
                , attribute "aria-label" ("Remove annotation " ++ Tuple.first annotation)
                , onClick (DeleteAnnotation False annotation |> UpdateField)
                ]
                [ text "×" ]
            ]
        ]


informationBlock : Maybe String -> ApiData (List GettableAlert) -> Html SilenceFormMsg
informationBlock activeAlertId alerts =
    case alerts of
        Utils.Types.Initial ->
            p [] [ text "Add your matchers and select Preview alerts to check which alerts this silence covers." ]

        _ ->
            Views.Shared.SilencePreview.view activeAlertId alerts
                |> Html.map SetActiveAlert


silenceActionButtons : Maybe String -> SilenceFormMsg -> Html SilenceFormMsg
silenceActionButtons maybeId resetClick =
    div [ class "silence-actions silence-submit" ]
        [ button
            [ class "btn btn-primary"
            , onClick CreateSilence
            ]
            [ text
                (case maybeId of
                    Just _ ->
                        "Save changes"

                    Nothing ->
                        "Create silence"
                )
            ]
        , button [ class "btn btn-outline-info", onClick PreviewSilence ]
            [ text "Preview alerts" ]
        , button [ class "btn btn-link", onClick resetClick ]
            [ text "Reset" ]
        ]
